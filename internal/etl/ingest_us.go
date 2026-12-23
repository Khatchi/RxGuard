package etl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/terminology"
	"github.com/Khatchi/rxguard/internal/etl/sources"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type IngestUSOptions struct {
	OpenFDANDCPath    string
	FDAUNIIPath       string
	OpenFDALabelsPath string
	RxNormDir         string
	CanadaDPDBulkPath string
	NHSDMDPath        string
	EMAMedicinesPath  string
	RejectsPath       string
	Limit             int
	OverlaySeed       SeedOptions
	VersionID         string
	Verify            bool
	Publish           bool
}

type IngestUSSummary struct {
	VersionID             string
	RecordsScanned        int
	RecordsRejected       int
	RejectReasons         map[string]int
	CuratedSubstances     int
	BulkSubstancesAdded   int
	BulkClinicalDrugs     int
	BulkProductsAdded     int
	BulkPackagesAdded     int
	BulkExternalCodes     int
	RegionStats           map[string]RegionReconcileStats
	VerifiedChecks        int
	Published             bool
	CatalogOnlySubstances int
}

type rejectRecord struct {
	ProductNDC string `json:"product_ndc,omitempty"`
	BrandName  string `json:"brand_name,omitempty"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail,omitempty"`
}

// RunIngestGlobal is a readable alias for RunIngestUS when ingesting multi-region catalogs (US, CA, GB, EU).
func RunIngestGlobal(ctx context.Context, pool *pgxpool.Pool, opts IngestUSOptions) (*IngestUSSummary, error) {
	return RunIngestUS(ctx, pool, opts)
}

// RunIngestUS executes the streaming US & multi-region bulk ingestion pipeline (openFDA NDC + optional FDA UNII,
// openFDA Labels, non-restricted RxNorm RRF, Health Canada DPD bulk, UK NHS dm+d, and EU EMA), overlaid with
// the pharmacist-curated seed & clinical rules, loaded via PostgreSQL COPY, verified, and promoted atomically.
func RunIngestUS(ctx context.Context, pool *pgxpool.Pool, opts IngestUSOptions) (*IngestUSSummary, error) {
	hasAnySource := strings.TrimSpace(opts.OpenFDANDCPath) != "" ||
		strings.TrimSpace(opts.CanadaDPDBulkPath) != "" ||
		strings.TrimSpace(opts.NHSDMDPath) != "" ||
		strings.TrimSpace(opts.EMAMedicinesPath) != ""
	if !hasAnySource {
		return nil, errors.New("at least one bulk source path (--openfda-ndc, --canada-dpd-bulk, --nhs-dmd, or --ema-medicines) is required")
	}

	// 1. Optional enrichment indices (loaded into compact lookup maps before streaming NDCs).
	uniiByName := map[string]sources.FDAUNIIRecord{}
	uniiByCode := map[string]sources.FDAUNIIRecord{}
	if opts.FDAUNIIPath != "" {
		if err := sources.StreamFDAUNII(opts.FDAUNIIPath, 0, func(rec sources.FDAUNIIRecord) error {
			uniiByCode[rec.UNII] = rec
			key := normalizeIngredientKey(rec.PreferredTerm)
			if key != "" {
				if _, exists := uniiByName[key]; !exists {
					uniiByName[key] = rec
				}
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("stream fda unii: %w", err)
		}
	}

	rxnormSCDName := map[string]string{}
	rxnormATCByRxCUI := map[string][]string{}
	if opts.RxNormDir != "" {
		consoPath := filepath.Join(opts.RxNormDir, "RXNCONSO.RRF")
		if err := sources.StreamRxNormCONSO(consoPath, 0, func(c sources.RxNormConcept) error {
			switch {
			case c.SAB == "RXNORM" && c.TTY == "SCD":
				if _, exists := rxnormSCDName[c.RxCUI]; !exists {
					rxnormSCDName[c.RxCUI] = c.Str
				}
			case c.SAB == "ATC" && c.Code != "":
				rxnormATCByRxCUI[c.RxCUI] = appendUnique(rxnormATCByRxCUI[c.RxCUI], c.Code)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("stream rxnorm conso: %w", err)
		}
	}

	monographByProductNDC := map[string]map[string]string{}
	monographBySetID := map[string]map[string]string{}
	if opts.OpenFDALabelsPath != "" {
		if err := sources.StreamOpenFDALabels(opts.OpenFDALabelsPath, 0, func(rec sources.OpenFDALabelRecord) error {
			secs := rec.MonographSections()
			if len(secs) == 0 {
				return nil
			}
			if rec.SetID != "" {
				monographBySetID[rec.SetID] = secs
			}
			for _, setID := range rec.OpenFDA.SPLSetID {
				if setID != "" {
					monographBySetID[setID] = secs
				}
			}
			for _, pndc := range rec.OpenFDA.ProductNDC {
				if pndc != "" {
					monographByProductNDC[pndc] = secs
				}
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("stream openfda labels: %w", err)
		}
	}

	// Open optional JSONL quarantine file for rejected/malformed openFDA records.
	var rejectWriter *bufio.Writer
	var rejectFile *os.File
	if opts.RejectsPath != "" {
		cleanRej := filepath.Clean(opts.RejectsPath)
		if err := os.MkdirAll(filepath.Dir(cleanRej), 0o750); err != nil {
			return nil, fmt.Errorf("create rejects directory: %w", err)
		}
		rf, err := os.OpenFile(cleanRej, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open rejects file %s: %w", cleanRej, err)
		}
		rejectFile = rf
		rejectWriter = bufio.NewWriter(rf)
		defer func() {
			_ = rejectWriter.Flush()
			_ = rejectFile.Close()
		}()
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin ingest-us tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := sqlcgen.New(tx)

	// 2. Stage curated seed + 4 clinical rule packs first (establishes screened substances & golden rules).
	seedOpts := opts.OverlaySeed
	versionID := opts.VersionID
	if versionID == "" {
		versionID = fmt.Sprintf("%s-us-bulk", time.Now().UTC().Format("2006.01.02-150405"))
	}
	seedOpts.VersionID = versionID

	state, err := seedCuratedIntoTx(ctx, q, seedOpts)
	if err != nil {
		return nil, fmt.Errorf("stage curated overlay: %w", err)
	}

	// Register additional bulk provenance source for FDA SRS UNII when used.
	if opts.FDAUNIIPath != "" {
		if err := q.UpsertProvenanceSource(ctx, sqlcgen.UpsertProvenanceSourceParams{
			SourceID:    "fda_srs_unii",
			Name:        "FDA Global Substance Registration System (UNII)",
			Authority:   "U.S. FDA",
			LicenseType: "Public Domain (US Government)",
			HomepageUrl: "https://precision.fda.gov/uniisearch",
		}); err != nil {
			return nil, fmt.Errorf("upsert fda_srs_unii source: %w", err)
		}
	}

	// 3. Stream openFDA NDC bulk records and stage deduplicated rows for PostgreSQL COPY.
	summary := &IngestUSSummary{
		VersionID:         versionID,
		RejectReasons:     map[string]int{},
		RegionStats:       map[string]RegionReconcileStats{},
		CuratedSubstances: state.summary.SubstancesCount,
	}

	var bulkClasses []BulkPharmClassRow
	var bulkSubstances []BulkSubstanceRow
	var bulkSubClasses []BulkSubstanceClassRow
	var bulkDrugs []BulkClinicalDrugRow
	var bulkIngredients []BulkIngredientRow
	var bulkProducts []BulkProductRow
	var bulkPackages []BulkPackageRow
	var bulkExtCodes []BulkExternalCodeRow

	seenSubClasses := map[string]struct{}{}
	seenDrugByKey := map[string]uuid.UUID{}
	seenDrugByCrossBorderKey := map[string]uuid.UUID{}
	for cbKey, cdID := range state.crossBorderKeyToID {
		seenDrugByCrossBorderKey[cbKey] = cdID
	}
	seenProductIDs := map[uuid.UUID]struct{}{}

	recordReject := func(ndc, brand, reason, detail string) {
		summary.RecordsRejected++
		summary.RejectReasons[reason]++
		if rejectWriter != nil {
			line, err := json.Marshal(rejectRecord{
				ProductNDC: ndc,
				BrandName:  brand,
				Reason:     reason,
				Detail:     detail,
			})
			if err == nil {
				_, _ = rejectWriter.Write(line)
				_ = rejectWriter.WriteByte('\n')
			}
		}
	}

	addExtCode := func(sys, val, entityType string, entityID uuid.UUID, primary bool) {
		if val == "" {
			return
		}
		k := extCodeDedupKey(sys, val, entityType, entityID)
		if _, exists := state.seenExtCodes[k]; exists {
			return
		}
		state.seenExtCodes[k] = struct{}{}
		bulkExtCodes = append(bulkExtCodes, BulkExternalCodeRow{
			DatasetVersionID: versionID,
			CodeSystem:       sys,
			CodeValue:        val,
			EntityType:       entityType,
			EntityID:         entityID,
			IsPrimary:        primary,
		})
	}

	addClass := func(sys, code, name string) uuid.UUID {
		k := sys + ":" + code
		if existing, ok := state.classKeyToID[k]; ok {
			return existing
		}
		cid := deterministicUUID(versionID, "class", k)
		state.classKeyToID[k] = cid
		bulkClasses = append(bulkClasses, BulkPharmClassRow{
			ClassID:          cid,
			DatasetVersionID: versionID,
			System:           sys,
			Code:             code,
			Name:             name,
		})
		return cid
	}

	linkSubClass := func(subID, classID uuid.UUID) {
		k := subID.String() + "|" + classID.String()
		if _, exists := seenSubClasses[k]; exists {
			return
		}
		seenSubClasses[k] = struct{}{}
		bulkSubClasses = append(bulkSubClasses, BulkSubstanceClassRow{
			SubstanceID: subID,
			ClassID:     classID,
		})
	}

	resolveOrCreateSubstance := func(rawName, candidateUNII string) uuid.UUID {
		innKey := normalizeIngredientKey(rawName)
		u := strings.ToUpper(strings.TrimSpace(candidateUNII))
		if u == "" {
			if rec, ok := uniiByName[innKey]; ok {
				u = rec.UNII
			}
		}
		if u != "" {
			if sid, ok := state.uniiToID[u]; ok {
				return sid
			}
		}
		if sid, ok := state.innToID[innKey]; ok {
			return sid
		}

		subKey := innKey
		if u != "" {
			subKey = u
		}
		sid := deterministicUUID(versionID, "substance", subKey)
		displayName := titleCaseDrugName(rawName)
		subType := "moiety"
		var uniiPtr, casPtr, inchiPtr, mfPtr *string
		if u != "" {
			uniiCopy := u
			uniiPtr = &uniiCopy
			state.uniiToID[u] = sid
			if rec, ok := uniiByCode[u]; ok {
				if rec.CASNumber != "" {
					v := rec.CASNumber
					casPtr = &v
				}
				if rec.InChIKey != "" {
					v := rec.InChIKey
					inchiPtr = &v
				}
				if rec.MolecularFormula != "" {
					v := rec.MolecularFormula
					mfPtr = &v
				}
				if rec.SubstanceType != "" {
					subType = rec.SubstanceType
				}
			}
		}
		state.innToID[innKey] = sid

		provJSON, _ := json.Marshal(map[string]any{"source": "OPENFDA_NDC"})
		bulkSubstances = append(bulkSubstances, BulkSubstanceRow{
			SubstanceID:      sid,
			DatasetVersionID: versionID,
			UNII:             uniiPtr,
			CASNumber:        casPtr,
			InChIKey:         inchiPtr,
			INNName:          innKey,
			DisplayName:      displayName,
			SubstanceType:    subType,
			MolecularFormula: mfPtr,
			CDSCoverage:      "catalog_only",
			Provenance:       provJSON,
		})
		if u != "" {
			addExtCode("UNII", u, "substance", sid, true)
		}
		return sid
	}

	if strings.TrimSpace(opts.OpenFDANDCPath) != "" {
		if err := sources.StreamOpenFDANDC(opts.OpenFDANDCPath, opts.Limit, func(rec sources.OpenFDANDCRecord) error {
		summary.RecordsScanned++

		if !rec.Finished {
			recordReject(rec.ProductNDC, rec.BrandName, "unfinished_product", rec.ProductType)
			return nil
		}
		if !isHumanDrugProductType(rec.ProductType) {
			recordReject(rec.ProductNDC, rec.BrandName, "non_human_product", rec.ProductType)
			return nil
		}
		if len(rec.ActiveIngredients) == 0 {
			recordReject(rec.ProductNDC, rec.BrandName, "no_active_ingredients", "")
			return nil
		}

		// Parse and validate every active ingredient + UCUM strength first.
		type parsedIng struct {
			subID    uuid.UUID
			name     string
			strength terminology.Strength
		}
		parsed := make([]parsedIng, 0, len(rec.ActiveIngredients))
		seenIngSubs := map[uuid.UUID]struct{}{}
		rejected := false
		for i, ing := range rec.ActiveIngredients {
			if strings.TrimSpace(ing.Name) == "" {
				recordReject(rec.ProductNDC, rec.BrandName, "empty_ingredient_name", "")
				rejected = true
				break
			}
			st, parseErr := terminology.ParseStrength(ing.Strength)
			if parseErr != nil {
				// Quarantine malformed/out-of-range strengths and continue streaming remaining records.
				recordReject(rec.ProductNDC, rec.BrandName, "invalid_strength", fmt.Sprintf("%s: %s (%v)", ing.Name, ing.Strength, parseErr))
				rejected = true
				break
			}
			candUNII := ""
			if len(rec.ActiveIngredients) == 1 && len(rec.OpenFDA.UNII) == 1 {
				candUNII = rec.OpenFDA.UNII[0]
			} else if len(rec.OpenFDA.UNII) == len(rec.ActiveIngredients) {
				candUNII = rec.OpenFDA.UNII[i]
			}
			sid := resolveOrCreateSubstance(ing.Name, candUNII)
			if _, dup := seenIngSubs[sid]; dup {
				continue
			}
			seenIngSubs[sid] = struct{}{}
			parsed = append(parsed, parsedIng{
				subID:    sid,
				name:     ing.Name,
				strength: st,
			})
		}
		if rejected {
			return nil
		}
		if len(parsed) == 0 {
			recordReject(rec.ProductNDC, rec.BrandName, "no_valid_ingredients", "")
			return nil
		}

		// Normalize route, dosage form, and canonical drug dedup key.
		route := "UNKNOWN"
		if len(rec.Route) > 0 {
			route = terminology.NormalizeRoute(rec.Route[0])
		}
		dosageForm := titleCaseDrugName(strings.TrimSpace(rec.DosageForm))
		if dosageForm == "" {
			dosageForm = "Unknown"
		}

		keyParts := make([]string, 0, len(parsed))
		for _, p := range parsed {
			keyParts = append(keyParts, fmt.Sprintf("%s=%s:%s/%s:%s",
				p.subID.String(),
				p.strength.NumeratorValue.String(), p.strength.NumeratorUCUM,
				p.strength.DenominatorValue.String(), p.strength.DenominatorUCUM,
			))
		}
		slices.Sort(keyParts)
		canonicalKey := strings.Join(keyParts, "+") + "|" + strings.ToUpper(dosageForm) + "|" + route
		cbKey := buildCrossBorderKey(keyParts, dosageForm, route)

		// Choose preferred RxCUI (preferring RxNorm SCD if RRF was loaded).
		preferredRxCUI := selectPreferredRxCUI(rec.OpenFDA.RxCUI, rxnormSCDName)

		var cdID uuid.UUID
		if existingID, ok := seenDrugByKey[canonicalKey]; ok {
			cdID = existingID
		} else if preferredRxCUI != "" && state.rxcuiToID[preferredRxCUI] != uuid.Nil {
			// Match against curated seed drug (or earlier bulk drug) carrying the same RxCUI.
			cdID = state.rxcuiToID[preferredRxCUI]
			seenDrugByKey[canonicalKey] = cdID
			seenDrugByCrossBorderKey[cbKey] = cdID
		} else {
			cdID = deterministicUUID(versionID, "clinical_drug_bulk", canonicalKey)
			seenDrugByKey[canonicalKey] = cdID
			if _, hasCB := seenDrugByCrossBorderKey[cbKey]; !hasCB {
				seenDrugByCrossBorderKey[cbKey] = cdID
			}

			var rxcuiPtr *string
			if preferredRxCUI != "" {
				if _, used := state.rxcuiToID[preferredRxCUI]; !used {
					rc := preferredRxCUI
					rxcuiPtr = &rc
					state.rxcuiToID[preferredRxCUI] = cdID
				}
			}

			canonicalName := buildCanonicalDrugName(rec, parsed[0].name, dosageForm, route, preferredRxCUI, rxnormSCDName)
			provJSON, _ := json.Marshal(map[string]any{"source": "OPENFDA_NDC", "product_ndc": rec.ProductNDC})

			bulkDrugs = append(bulkDrugs, BulkClinicalDrugRow{
				ClinicalDrugID:   cdID,
				DatasetVersionID: versionID,
				RxCUI:            rxcuiPtr,
				CanonicalName:    canonicalName,
				DosageForm:       dosageForm,
				Route:            route,
				IsCombination:    len(parsed) > 1,
				Provenance:       provJSON,
			})
			for _, p := range parsed {
				bulkIngredients = append(bulkIngredients, BulkIngredientRow{
					ClinicalDrugID:   cdID,
					SubstanceID:      p.subID,
					NumeratorValue:   p.strength.NumeratorValue,
					NumeratorUCUM:    p.strength.NumeratorUCUM,
					DenominatorValue: p.strength.DenominatorValue,
					DenominatorUCUM:  p.strength.DenominatorUCUM,
				})
			}
		}

		// Crosswalk all openFDA RxCUIs and optional RxNorm WHO_ATC classes.
		for idx, rxcui := range rec.OpenFDA.RxCUI {
			rxcui = strings.TrimSpace(rxcui)
			if rxcui == "" {
				continue
			}
			addExtCode("RXNORM", rxcui, "clinical_drug", cdID, idx == 0)
			for _, atc := range rxnormATCByRxCUI[rxcui] {
				cid := addClass("WHO_ATC", atc, atc)
				for _, p := range parsed {
					linkSubClass(p.subID, cid)
					addExtCode("ATC", atc, "substance", p.subID, false)
				}
			}
		}

		// Attach FDA EPC / MoA pharmacologic classes from openFDA pharm_class tags.
		for _, rawClass := range rec.PharmClass {
			sys, code, label, ok := parseOpenFDAPharmClass(rawClass)
			if !ok {
				continue
			}
			cid := addClass(sys, code, label)
			for _, p := range parsed {
				linkSubClass(p.subID, cid)
			}
		}

		// Attach marketed product + normalized 11-digit NDC packages + optional SPL monograph.
		brand := strings.TrimSpace(rec.BrandName)
		if brand == "" {
			brand = strings.TrimSpace(rec.GenericName)
		}
		if brand == "" {
			brand = rec.ProductNDC
		}
		prodID := deterministicUUID(versionID, "product_bulk", rec.ProductNDC)
		if _, dupProd := seenProductIDs[prodID]; dupProd {
			return nil
		}
		seenProductIDs[prodID] = struct{}{}

		manufacturer := strings.TrimSpace(rec.LabelerName)
		if manufacturer == "" && len(rec.OpenFDA.ManufacturerName) > 0 {
			manufacturer = strings.TrimSpace(rec.OpenFDA.ManufacturerName[0])
		}
		var mfgPtr, appPtr *string
		if manufacturer != "" {
			v := manufacturer
			mfgPtr = &v
		}
		if appNo := strings.TrimSpace(rec.ApplicationNumber); appNo != "" {
			appPtr = &appNo
		}

		monograph := lookupMonograph(rec, monographByProductNDC, monographBySetID)
		monoJSON, _ := json.Marshal(nonNilStringMap(monograph))
		prodProvJSON, _ := json.Marshal(map[string]any{"source": "OPENFDA_NDC", "product_ndc": rec.ProductNDC})

		bulkProducts = append(bulkProducts, BulkProductRow{
			ProductID:         prodID,
			DatasetVersionID:  versionID,
			ClinicalDrugID:    cdID,
			CountryCode:       "US",
			BrandName:         brand,
			IsGeneric:         strings.EqualFold(rec.MarketingCategory, "ANDA") || strings.Contains(strings.ToUpper(rec.MarketingCategory), "OTC"),
			ManufacturerName:  mfgPtr,
			RegulatoryAgency:  "FDA",
			MarketingStatus:   deriveMarketingStatus(rec.MarketingEndDate),
			ApprovalNumber:    appPtr,
			MonographSections: monoJSON,
			Provenance:        prodProvJSON,
		})

		seenPkgCodes := map[string]struct{}{}
		for _, pkg := range rec.Packaging {
			normNDC, err := terminology.NormalizeNDC(pkg.PackageNDC)
			if err != nil {
				continue
			}
			if _, dup := seenPkgCodes[normNDC]; dup {
				continue
			}
			seenPkgCodes[normNDC] = struct{}{}

			var descPtr *string
			if d := strings.TrimSpace(pkg.Description); d != "" {
				descPtr = &d
			}
			bulkPackages = append(bulkPackages, BulkPackageRow{
				PackageID:          deterministicUUID(versionID, "package_bulk", prodID.String()+":"+normNDC),
				ProductID:          prodID,
				CodeSystem:         "NDC",
				PackageCode:        normNDC,
				RawCode:            pkg.PackageNDC,
				PackageDescription: descPtr,
			})
			addExtCode("NDC", normNDC, "clinical_drug", cdID, true)
			addExtCode("NDC", normNDC, "product", prodID, false)
		}

		for _, setID := range rec.OpenFDA.SPLSetID {
			if s := strings.TrimSpace(setID); s != "" {
				addExtCode("DAILYMED_SETID", s, "product", prodID, false)
			}
		}

		return nil
		}); err != nil {
			return nil, fmt.Errorf("stream openfda ndc: %w", err)
		}
	}

	// 3b. Optional multi-region reconciliation (Health Canada DPD bulk, UK NHS dm+d, EU EMA).
	regCtx := &regionalStageContext{
		versionID:                versionID,
		seenDrugByKey:            seenDrugByKey,
		seenDrugByCrossBorderKey: seenDrugByCrossBorderKey,
		seenProductIDs:           seenProductIDs,
		bulkDrugs:                &bulkDrugs,
		bulkIngredients:          &bulkIngredients,
		bulkProducts:             &bulkProducts,
		bulkPackages:             &bulkPackages,
		resolveOrCreateSubstance: resolveOrCreateSubstance,
		addClass:                 addClass,
		linkSubClass:             linkSubClass,
		addExtCode:               addExtCode,
		recordReject:             recordReject,
	}
	if strings.TrimSpace(opts.CanadaDPDBulkPath) != "" {
		st, err := regCtx.stageCanadaDPDBulk(ctx, q, opts.CanadaDPDBulkPath, opts.Limit)
		if err != nil {
			return nil, err
		}
		summary.RegionStats["canada_dpd"] = st
	}
	if strings.TrimSpace(opts.NHSDMDPath) != "" {
		st, err := regCtx.stageNHSDMDBulk(ctx, q, opts.NHSDMDPath, opts.Limit)
		if err != nil {
			return nil, err
		}
		summary.RegionStats["nhs_dmd"] = st
	}
	if strings.TrimSpace(opts.EMAMedicinesPath) != "" {
		st, err := regCtx.stageEMABulk(ctx, q, opts.EMAMedicinesPath, opts.Limit)
		if err != nil {
			return nil, err
		}
		summary.RegionStats["ema_medicines"] = st
	}

	// 4. Bulk COPY staged rows into PostgreSQL in FK order.
	if _, err := CopyPharmClasses(ctx, tx, bulkClasses); err != nil {
		return nil, err
	}
	if _, err := CopySubstances(ctx, tx, bulkSubstances); err != nil {
		return nil, err
	}
	if _, err := CopySubstanceClasses(ctx, tx, bulkSubClasses); err != nil {
		return nil, err
	}
	if _, err := CopyClinicalDrugs(ctx, tx, bulkDrugs); err != nil {
		return nil, err
	}
	if _, err := CopyClinicalDrugIngredients(ctx, tx, bulkIngredients); err != nil {
		return nil, err
	}
	if _, err := CopyProducts(ctx, tx, bulkProducts); err != nil {
		return nil, err
	}
	if _, err := CopyProductPackages(ctx, tx, bulkPackages); err != nil {
		return nil, err
	}
	if _, err := CopyExternalCodes(ctx, tx, bulkExtCodes); err != nil {
		return nil, err
	}

	// 4b. Stage all clinical rule packs AFTER bulk substances exist so rules bind to bulk drugs
	// (e.g., Atorvastatin, Codeine, Allopurinol) and automatically upgrade their cds_coverage.
	ruleCounts, err := stageClinicalRulesIntoTx(ctx, q, state, seedOpts)
	if err != nil {
		return nil, fmt.Errorf("stage clinical rules: %w", err)
	}

	// 5. Refresh denormalized search documents & PostgreSQL planner statistics.
	if err := q.RefreshClinicalDrugSearchDocuments(ctx, versionID); err != nil {
		return nil, fmt.Errorf("refresh search documents: %w", err)
	}
	if err := AnalyzeCatalogTables(ctx, tx); err != nil {
		return nil, fmt.Errorf("analyze catalog tables: %w", err)
	}

	summary.BulkSubstancesAdded = len(bulkSubstances)
	summary.CatalogOnlySubstances = len(bulkSubstances) - ruleCounts.bulkCoveredSubs
	summary.BulkClinicalDrugs = len(bulkDrugs)
	summary.BulkProductsAdded = len(bulkProducts)
	summary.BulkPackagesAdded = len(bulkPackages)
	summary.BulkExternalCodes = len(bulkExtCodes)

	manifestBytes, err := json.Marshal(map[string]any{
		"ingest_mode":             "us_bulk_plus_curated_overlay",
		"records_scanned":         summary.RecordsScanned,
		"records_rejected":        summary.RecordsRejected,
		"reject_reasons":          summary.RejectReasons,
		"curated_substances":      summary.CuratedSubstances,
		"bulk_substances_added":   summary.BulkSubstancesAdded,
		"bulk_substances_covered": ruleCounts.bulkCoveredSubs,
		"catalog_only_substances": summary.CatalogOnlySubstances,
		"bulk_clinical_drugs":     summary.BulkClinicalDrugs,
		"bulk_products_added":     summary.BulkProductsAdded,
		"bulk_packages_added":     summary.BulkPackagesAdded,
		"bulk_external_codes":     summary.BulkExternalCodes,
		"region_reconciliation":   summary.RegionStats,
		"ddi_rules":               ruleCounts.ddiCount,
		"dosing_rules":            ruleCounts.dosingCount,
		"allergy_rules":           ruleCounts.allergyCount,
		"pgx_rules":               ruleCounts.pgxCount,
		"rules_skipped_unmatched": ruleCounts.skippedUnmatched,
		"loaded_at_utc":           time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal bulk manifest: %w", err)
	}
	if err := q.UpdateDatasetVersionManifest(ctx, sqlcgen.UpdateDatasetVersionManifestParams{
		VersionID: versionID,
		Manifest:  manifestBytes,
	}); err != nil {
		return nil, fmt.Errorf("update dataset manifest: %w", err)
	}

	// 6. Clinical Verification Gate (all golden safety assertions must pass before atomic publish).
	if opts.Verify {
		report, err := VerifySnapshot(ctx, q, versionID)
		if err != nil {
			return nil, fmt.Errorf("clinical verification gate failed: %w", err)
		}
		summary.VerifiedChecks = report.ChecksPassed
	}

	if opts.Publish {
		if err := q.ArchiveActiveDatasetVersions(ctx); err != nil {
			return nil, fmt.Errorf("archive previous active version: %w", err)
		}
		if _, err := q.ActivateDatasetVersion(ctx, versionID); err != nil {
			return nil, fmt.Errorf("activate dataset version %s: %w", versionID, err)
		}
		summary.Published = true
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit ingest-us tx: %w", err)
	}
	return summary, nil
}

func normalizeIngredientKey(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

func titleCaseDrugName(raw string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
	for i, w := range fields {
		if len(w) > 0 {
			fields[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(fields, " ")
}

func isHumanDrugProductType(pt string) bool {
	upper := strings.ToUpper(strings.TrimSpace(pt))
	return upper == "" || strings.Contains(upper, "HUMAN")
}

func selectPreferredRxCUI(rxcuis []string, scdNames map[string]string) string {
	for _, rc := range rxcuis {
		rc = strings.TrimSpace(rc)
		if rc == "" {
			continue
		}
		if _, isSCD := scdNames[rc]; isSCD {
			return rc
		}
	}
	for _, rc := range rxcuis {
		if trimmed := strings.TrimSpace(rc); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func buildCanonicalDrugName(rec sources.OpenFDANDCRecord, firstIngName, dosageForm, route, rxcui string, scdNames map[string]string) string {
	if rxcui != "" {
		if scd, ok := scdNames[rxcui]; ok && scd != "" {
			return scd
		}
	}
	base := titleCaseDrugName(rec.GenericName)
	if base == "" {
		base = titleCaseDrugName(firstIngName)
	}
	parts := make([]string, 0, len(rec.ActiveIngredients))
	for _, ing := range rec.ActiveIngredients {
		parts = append(parts, fmt.Sprintf("%s %s", titleCaseDrugName(ing.Name), strings.TrimSpace(ing.Strength)))
	}
	if len(parts) > 0 {
		base = strings.Join(parts, " / ")
	}
	if route != "" && route != "UNKNOWN" {
		return fmt.Sprintf("%s %s (%s)", base, dosageForm, titleCaseDrugName(route))
	}
	return fmt.Sprintf("%s %s", base, dosageForm)
}

// parseOpenFDAPharmClass converts openFDA strings like "HMG-CoA Reductase Inhibitor [EPC]"
// into RxGuard pharm_classes (system, code, name).
func parseOpenFDAPharmClass(raw string) (system, code, name string, ok bool) {
	s := strings.TrimSpace(raw)
	switch {
	case strings.HasSuffix(s, "[EPC]"):
		system = "FDA_EPC"
		name = strings.TrimSpace(strings.TrimSuffix(s, "[EPC]"))
	case strings.HasSuffix(s, "[MoA]"):
		system = "FDA_MOA"
		name = strings.TrimSpace(strings.TrimSuffix(s, "[MoA]"))
	case strings.HasSuffix(s, "[CS]"):
		system = "CHEMICAL_STRUCT"
		name = strings.TrimSpace(strings.TrimSuffix(s, "[CS]"))
	default:
		return "", "", "", false
	}
	if name == "" {
		return "", "", "", false
	}
	code = strings.ToUpper(strings.ReplaceAll(strings.Join(strings.Fields(name), "_"), "-", "_"))
	return system, code, name, true
}

func lookupMonograph(rec sources.OpenFDANDCRecord, byNDC, bySetID map[string]map[string]string) map[string]string {
	if m, ok := byNDC[rec.ProductNDC]; ok {
		return m
	}
	for _, setID := range rec.OpenFDA.SPLSetID {
		if m, ok := bySetID[setID]; ok {
			return m
		}
	}
	return nil
}

func deriveMarketingStatus(endDate string) string {
	if strings.TrimSpace(endDate) != "" {
		return "discontinued"
	}
	return "active"
}

func appendUnique(slice []string, val string) []string {
	if slices.Contains(slice, val) {
		return slice
	}
	return append(slice, val)
}
