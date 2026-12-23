package etl

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/terminology"
	"github.com/Khatchi/rxguard/internal/etl/sources"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/google/uuid"
)

// RegionReconcileStats tracks cross-border entity reconciliation outcomes per regulatory source.
type RegionReconcileStats struct {
	Scanned            int `json:"scanned"`
	MatchedToCanonical int `json:"matched_to_canonical"`
	RegionUniqueDrugs  int `json:"region_unique_drugs"`
	ProductsAdded      int `json:"products_added"`
	PackagesAdded      int `json:"packages_added"`
	Rejected           int `json:"rejected"`
}

// regionalStageContext bundles shared dedup maps and bulk staging slices for multi-region reconciliation.
type regionalStageContext struct {
	versionID                string
	seenDrugByKey            map[string]uuid.UUID
	seenDrugByCrossBorderKey map[string]uuid.UUID
	seenProductIDs           map[uuid.UUID]struct{}
	bulkDrugs                *[]BulkClinicalDrugRow
	bulkIngredients          *[]BulkIngredientRow
	bulkProducts             *[]BulkProductRow
	bulkPackages             *[]BulkPackageRow
	resolveOrCreateSubstance func(rawName, candidateUNII string) uuid.UUID
	addClass                 func(sys, code, name string) uuid.UUID
	linkSubClass             func(subID, classID uuid.UUID)
	addExtCode               func(sys, val, entityType string, entityID uuid.UUID, primary bool)
	recordReject             func(code, brand, reason, detail string)
}

// parsedRegionalIngredient holds one normalized active ingredient ready for cross-border matching.
type parsedRegionalIngredient struct {
	subID    uuid.UUID
	name     string
	strength terminology.Strength
}

// buildCrossBorderKey computes a coarse canonical key (sorted substances + UCUM strengths + form family + route)
// so US, Canadian, UK, and EU products reconcile onto one shared clinical_drug_id despite naming differences.
func buildCrossBorderKey(parts []string, dosageForm, route string) string {
	sorted := append([]string(nil), parts...)
	slices.Sort(sorted)
	return strings.Join(sorted, "+") + "|" + terminology.NormalizeDosageFormFamily(dosageForm) + "|" + terminology.NormalizeRoute(route)
}

// reconcileOrCreateDrug matches a regional product against existing canonical drugs (curated or US bulk)
// via exact or coarse cross-border key, creating a new region-unique clinical_drug only when unmatched.
func (rc *regionalStageContext) reconcileOrCreateDrug(
	sourceTag string,
	parsed []parsedRegionalIngredient,
	canonicalName string,
	dosageForm string,
	route string,
	stats *RegionReconcileStats,
) uuid.UUID {
	normRoute := terminology.NormalizeRoute(route)
	cleanForm := titleCaseDrugName(strings.TrimSpace(dosageForm))
	if cleanForm == "" {
		cleanForm = "Unknown"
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
	exactKey := strings.Join(keyParts, "+") + "|" + strings.ToUpper(cleanForm) + "|" + normRoute
	cbKey := buildCrossBorderKey(keyParts, cleanForm, normRoute)

	// Prefer exact key match, then coarse form-family cross-border match.
	if existingID, ok := rc.seenDrugByKey[exactKey]; ok {
		stats.MatchedToCanonical++
		return existingID
	}
	if existingID, ok := rc.seenDrugByCrossBorderKey[cbKey]; ok {
		stats.MatchedToCanonical++
		return existingID
	}

	// Net-new region-unique canonical clinical drug.
	cdID := deterministicUUID(rc.versionID, "clinical_drug_"+sourceTag, cbKey)
	rc.seenDrugByKey[exactKey] = cdID
	rc.seenDrugByCrossBorderKey[cbKey] = cdID
	stats.RegionUniqueDrugs++

	provJSON, _ := json.Marshal(map[string]any{"source": sourceTag})
	*rc.bulkDrugs = append(*rc.bulkDrugs, BulkClinicalDrugRow{
		ClinicalDrugID:   cdID,
		DatasetVersionID: rc.versionID,
		CanonicalName:    canonicalName,
		DosageForm:       cleanForm,
		Route:            normRoute,
		IsCombination:    len(parsed) > 1,
		Provenance:       provJSON,
	})
	for _, p := range parsed {
		*rc.bulkIngredients = append(*rc.bulkIngredients, BulkIngredientRow{
			ClinicalDrugID:   cdID,
			SubstanceID:      p.subID,
			NumeratorValue:   p.strength.NumeratorValue,
			NumeratorUCUM:    p.strength.NumeratorUCUM,
			DenominatorValue: p.strength.DenominatorValue,
			DenominatorUCUM:  p.strength.DenominatorUCUM,
		})
	}
	return cdID
}

// stageCanadaDPDBulk reconciles Health Canada DPD bulk products (DIN) onto canonical clinical drugs.
func (rc *regionalStageContext) stageCanadaDPDBulk(ctx context.Context, q *sqlcgen.Queries, path string, limit int) (RegionReconcileStats, error) {
	var stats RegionReconcileStats
	if err := q.UpsertProvenanceSource(ctx, sqlcgen.UpsertProvenanceSourceParams{
		SourceID:    "health_canada_dpd",
		Name:        "Health Canada Drug Product Database (DPD)",
		Authority:   "Health Canada",
		LicenseType: "Open Government Licence - Canada",
		HomepageUrl: "https://health-products.canada.ca/dpd-bdpp/",
	}); err != nil {
		return stats, fmt.Errorf("upsert health_canada_dpd source: %w", err)
	}

	prods, err := sources.LoadDPDBulk(path, limit)
	if err != nil {
		return stats, fmt.Errorf("load health canada dpd bulk: %w", err)
	}

	for _, rec := range prods {
		stats.Scanned++
		if len(rec.Ingredients) == 0 {
			stats.Rejected++
			rc.recordReject(rec.DIN, rec.BrandName, "dpd_no_active_ingredients", "")
			continue
		}

		parsed, rejectReason := parseTypedRegionalIngredients(rc, rec.Ingredients, func(i sources.DPDBulkIngredient) (string, string) {
			return i.Name, i.FormattedStrength
		})
		if rejectReason != "" {
			stats.Rejected++
			rc.recordReject(rec.DIN, rec.BrandName, "dpd_"+rejectReason, "")
			continue
		}

		prodID := deterministicUUID(rc.versionID, "product_ca_din", rec.DIN)
		if _, dup := rc.seenProductIDs[prodID]; dup {
			continue
		}
		rc.seenProductIDs[prodID] = struct{}{}

		canonicalName := formatRegionalCanonicalName(parsed, rec.DosageForm, rec.Route)
		cdID := rc.reconcileOrCreateDrug("HEALTH_CANADA_DPD", parsed, canonicalName, rec.DosageForm, rec.Route, &stats)

		var mfgPtr, dinPtr *string
		if rec.ManufacturerName != "" {
			v := rec.ManufacturerName
			mfgPtr = &v
		}
		if rec.DIN != "" {
			v := rec.DIN
			dinPtr = &v
		}
		provJSON, _ := json.Marshal(map[string]any{"source": "HEALTH_CANADA_DPD", "din": rec.DIN})
		*rc.bulkProducts = append(*rc.bulkProducts, BulkProductRow{
			ProductID:        prodID,
			DatasetVersionID: rc.versionID,
			ClinicalDrugID:   cdID,
			CountryCode:      "CA",
			BrandName:        firstString(rec.BrandName, canonicalName),
			IsGeneric:        false,
			ManufacturerName: mfgPtr,
			RegulatoryAgency: "Health Canada",
			MarketingStatus:  firstString(rec.MarketingStatus, "active"),
			ApprovalNumber:   dinPtr,
			Provenance:       provJSON,
		})
		stats.ProductsAdded++

		desc := fmt.Sprintf("DIN %s (%s)", rec.DIN, rec.DosageForm)
		*rc.bulkPackages = append(*rc.bulkPackages, BulkPackageRow{
			PackageID:          deterministicUUID(rc.versionID, "package_ca_din", prodID.String()+":"+rec.DIN),
			ProductID:          prodID,
			CodeSystem:         "DIN",
			PackageCode:        rec.DIN,
			RawCode:            rec.DIN,
			PackageDescription: &desc,
		})
		stats.PackagesAdded++

		rc.addExtCode("DIN", rec.DIN, "clinical_drug", cdID, true)
		rc.addExtCode("DIN", rec.DIN, "product", prodID, false)
	}
	return stats, nil
}

// stageNHSDMDBulk reconciles UK NHS dm+d VMP/AMP/AMPP products (SNOMED CT + AMPP) onto canonical clinical drugs.
func (rc *regionalStageContext) stageNHSDMDBulk(ctx context.Context, q *sqlcgen.Queries, path string, limit int) (RegionReconcileStats, error) {
	var stats RegionReconcileStats
	if err := q.UpsertProvenanceSource(ctx, sqlcgen.UpsertProvenanceSourceParams{
		SourceID:    "nhs_dmd",
		Name:        "NHS Dictionary of Medicines and Devices (dm+d)",
		Authority:   "NHS Business Services Authority (UK)",
		LicenseType: "Open Government Licence v3.0",
		HomepageUrl: "https://www.nhsbsa.nhs.uk/pharmacies-gp-practices-and-appliance-contractors/dictionary-medicines-and-devices-dmd",
	}); err != nil {
		return stats, fmt.Errorf("upsert nhs_dmd source: %w", err)
	}

	prods, err := sources.LoadNHSDMD(path, limit)
	if err != nil {
		return stats, fmt.Errorf("load nhs dm+d: %w", err)
	}

	for _, rec := range prods {
		stats.Scanned++
		if len(rec.Ingredients) == 0 {
			stats.Rejected++
			rc.recordReject(rec.APID, rec.BrandName, "dmd_no_active_ingredients", "")
			continue
		}

		parsed, rejectReason := parseTypedRegionalIngredients(rc, rec.Ingredients, func(i sources.NHSDMDIngredient) (string, string) {
			return i.Name, i.FormattedStrength
		})
		if rejectReason != "" {
			stats.Rejected++
			rc.recordReject(rec.APID, rec.BrandName, "dmd_"+rejectReason, "")
			continue
		}

		prodID := deterministicUUID(rc.versionID, "product_gb_apid", rec.APID)
		if _, dup := rc.seenProductIDs[prodID]; dup {
			continue
		}
		rc.seenProductIDs[prodID] = struct{}{}

		canonicalName := firstString(rec.CanonicalName, formatRegionalCanonicalName(parsed, rec.DosageForm, rec.Route))
		cdID := rc.reconcileOrCreateDrug("NHS_DMD", parsed, canonicalName, rec.DosageForm, rec.Route, &stats)

		var mfgPtr, apidPtr *string
		if rec.ManufacturerName != "" {
			v := rec.ManufacturerName
			mfgPtr = &v
		}
		if rec.APID != "" {
			v := rec.APID
			apidPtr = &v
		}
		provJSON, _ := json.Marshal(map[string]any{"source": "NHS_DMD", "vpid": rec.VPID, "apid": rec.APID})
		*rc.bulkProducts = append(*rc.bulkProducts, BulkProductRow{
			ProductID:        prodID,
			DatasetVersionID: rc.versionID,
			ClinicalDrugID:   cdID,
			CountryCode:      "GB",
			BrandName:        firstString(rec.BrandName, canonicalName),
			IsGeneric:        false,
			ManufacturerName: mfgPtr,
			RegulatoryAgency: "MHRA / NHS dm+d",
			MarketingStatus:  "active",
			ApprovalNumber:   apidPtr,
			Provenance:       provJSON,
		})
		stats.ProductsAdded++

		// Map dm+d VMP SNOMED CT ID onto the canonical clinical_drug for UK EHR code resolution.
		if rec.VPID != "" {
			rc.addExtCode("SNOMED_CT", rec.VPID, "clinical_drug", cdID, false)
		}
		for _, pack := range rec.Packs {
			var descPtr *string
			if pack.Description != "" {
				v := pack.Description
				descPtr = &v
			}
			*rc.bulkPackages = append(*rc.bulkPackages, BulkPackageRow{
				PackageID:          deterministicUUID(rc.versionID, "package_gb_ampp", prodID.String()+":"+pack.APPID),
				ProductID:          prodID,
				CodeSystem:         "AMPP",
				PackageCode:        pack.APPID,
				RawCode:            pack.APPID,
				PackageDescription: descPtr,
			})
			stats.PackagesAdded++
			// dm+d AMPP IDs are SNOMED CT UK extension identifiers.
			rc.addExtCode("SNOMED_CT", pack.APPID, "clinical_drug", cdID, false)
			rc.addExtCode("SNOMED_CT", pack.APPID, "product", prodID, false)
		}
	}
	return stats, nil
}

// stageEMABulk reconciles EU EMA authorized human medicines onto canonical clinical drugs.
func (rc *regionalStageContext) stageEMABulk(ctx context.Context, q *sqlcgen.Queries, path string, limit int) (RegionReconcileStats, error) {
	var stats RegionReconcileStats
	if err := q.UpsertProvenanceSource(ctx, sqlcgen.UpsertProvenanceSourceParams{
		SourceID:    "ema_medicines",
		Name:        "European Medicines Agency (EMA) Authorised Medicines",
		Authority:   "European Medicines Agency",
		LicenseType: "Open Reuse with Attribution (EMA)",
		HomepageUrl: "https://www.ema.europa.eu/en/medicines",
	}); err != nil {
		return stats, fmt.Errorf("upsert ema_medicines source: %w", err)
	}

	if err := sources.StreamEMAMedicines(path, limit, func(rec sources.EMAMedicineRecord) error {
		stats.Scanned++
		if len(rec.ActiveSubstances) == 0 {
			stats.Rejected++
			rc.recordReject(rec.ProductNumber, rec.MedicineName, "ema_no_active_substances", "")
			return nil
		}

		// Parse strength when provided; EMA EPAR rows without granular strength default to 1 unit for catalog linking.
		strengths := splitEMAStrengths(rec.Strength, len(rec.ActiveSubstances))
		parsed := make([]parsedRegionalIngredient, 0, len(rec.ActiveSubstances))
		seenSubs := map[uuid.UUID]struct{}{}
		badStrength := false
		for i, subName := range rec.ActiveSubstances {
			st, err := terminology.ParseStrength(strengths[i])
			if err != nil {
				stats.Rejected++
				rc.recordReject(rec.ProductNumber, rec.MedicineName, "ema_invalid_strength", strengths[i])
				badStrength = true
				break
			}
			sid := rc.resolveOrCreateSubstance(subName, "")
			if _, dup := seenSubs[sid]; dup {
				continue
			}
			seenSubs[sid] = struct{}{}
			parsed = append(parsed, parsedRegionalIngredient{
				subID:    sid,
				name:     subName,
				strength: st,
			})
		}
		if badStrength || len(parsed) == 0 {
			return nil
		}

		keyID := firstString(rec.ProductNumber, rec.MedicineName)
		prodID := deterministicUUID(rc.versionID, "product_eu_ema", keyID)
		if _, dup := rc.seenProductIDs[prodID]; dup {
			return nil
		}
		rc.seenProductIDs[prodID] = struct{}{}

		canonicalName := formatRegionalCanonicalName(parsed, rec.DosageForm, rec.Route)
		cdID := rc.reconcileOrCreateDrug("EMA_MEDICINES", parsed, canonicalName, rec.DosageForm, rec.Route, &stats)

		if rec.ATCCode != "" {
			cid := rc.addClass("WHO_ATC", rec.ATCCode, rec.ATCCode)
			for _, p := range parsed {
				rc.linkSubClass(p.subID, cid)
				rc.addExtCode("ATC", rec.ATCCode, "substance", p.subID, false)
			}
		}

		var mfgPtr, appPtr *string
		if rec.HolderName != "" {
			v := rec.HolderName
			mfgPtr = &v
		}
		if rec.ProductNumber != "" {
			v := rec.ProductNumber
			appPtr = &v
		}
		provJSON, _ := json.Marshal(map[string]any{"source": "EMA_MEDICINES", "product_number": rec.ProductNumber})
		*rc.bulkProducts = append(*rc.bulkProducts, BulkProductRow{
			ProductID:        prodID,
			DatasetVersionID: rc.versionID,
			ClinicalDrugID:   cdID,
			CountryCode:      "EU",
			BrandName:        rec.MedicineName,
			IsGeneric:        false,
			ManufacturerName: mfgPtr,
			RegulatoryAgency: "EMA",
			MarketingStatus:  firstString(rec.MarketingStatus, "active"),
			ApprovalNumber:   appPtr,
			Provenance:       provJSON,
		})
		stats.ProductsAdded++
		return nil
	}); err != nil {
		return stats, fmt.Errorf("stream ema medicines: %w", err)
	}
	return stats, nil
}

// parseTypedRegionalIngredients normalizes strongly typed regional ingredient slices into deduplicated UCUM entries.
func parseTypedRegionalIngredients[T any](
	rc *regionalStageContext,
	items []T,
	extract func(T) (name string, strength string),
) ([]parsedRegionalIngredient, string) {
	parsed := make([]parsedRegionalIngredient, 0, len(items))
	seenSubs := map[uuid.UUID]struct{}{}
	for _, item := range items {
		name, strengthRaw := extract(item)
		if strings.TrimSpace(name) == "" {
			return nil, "empty_ingredient_name"
		}
		st, err := terminology.ParseStrength(strengthRaw)
		if err != nil {
			return nil, "invalid_strength"
		}
		sid := rc.resolveOrCreateSubstance(name, "")
		if _, dup := seenSubs[sid]; dup {
			continue
		}
		seenSubs[sid] = struct{}{}
		parsed = append(parsed, parsedRegionalIngredient{
			subID:    sid,
			name:     name,
			strength: st,
		})
	}
	if len(parsed) == 0 {
		return nil, "no_valid_ingredients"
	}
	return parsed, ""
}

// formatRegionalCanonicalName synthesizes a clean canonical display name for net-new regional clinical drugs.
func formatRegionalCanonicalName(parsed []parsedRegionalIngredient, dosageForm, route string) string {
	parts := make([]string, 0, len(parsed))
	for _, p := range parsed {
		str := fmt.Sprintf("%s %s", p.strength.NumeratorValue.String(), p.strength.NumeratorUCUM)
		if p.strength.DenominatorUCUM != "1" {
			str += fmt.Sprintf("/%s %s", p.strength.DenominatorValue.String(), p.strength.DenominatorUCUM)
		}
		parts = append(parts, fmt.Sprintf("%s %s", titleCaseDrugName(p.name), str))
	}
	form := titleCaseDrugName(strings.TrimSpace(dosageForm))
	if form == "" {
		form = "Product"
	}
	normRoute := terminology.NormalizeRoute(route)
	if normRoute != "" && normRoute != "UNKNOWN" {
		return fmt.Sprintf("%s %s (%s)", strings.Join(parts, " / "), form, titleCaseDrugName(normRoute))
	}
	return fmt.Sprintf("%s %s", strings.Join(parts, " / "), form)
}

// splitEMAStrengths aligns slash-separated EMA strength strings to active substance count.
func splitEMAStrengths(raw string, count int) []string {
	out := make([]string, count)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		for i := range out {
			out[i] = "1 1/1"
		}
		return out
	}
	parts := strings.Split(trimmed, ";")
	for i := range out {
		if i < len(parts) && strings.TrimSpace(parts[i]) != "" {
			out[i] = strings.TrimSpace(parts[i])
		} else {
			out[i] = strings.TrimSpace(parts[0])
		}
	}
	return out
}

// firstString returns the first non-empty trimmed string from values.
func firstString(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
