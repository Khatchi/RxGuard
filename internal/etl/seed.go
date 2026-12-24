package etl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/terminology"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

type SeedFile struct {
	SchemaVersion string             `yaml:"schema_version"`
	DatasetTag    string             `yaml:"dataset_tag"`
	Sources       []SeedSource       `yaml:"sources"`
	PharmClasses  []SeedPharmClass   `yaml:"pharm_classes"`
	Substances    []SeedSubstance    `yaml:"substances"`
	ClinicalDrugs []SeedClinicalDrug `yaml:"clinical_drugs"`
}

type SeedSource struct {
	SourceID    string `yaml:"source_id"`
	Name        string `yaml:"name"`
	Authority   string `yaml:"authority"`
	LicenseType string `yaml:"license_type"`
	HomepageURL string `yaml:"homepage_url"`
}

type SeedPharmClass struct {
	System string `yaml:"system"`
	Code   string `yaml:"code"`
	Name   string `yaml:"name"`
}

type SeedSubstance struct {
	UNII             string         `yaml:"unii"`
	CASNumber        string         `yaml:"cas_number"`
	INNName          string         `yaml:"inn_name"`
	DisplayName      string         `yaml:"display_name"`
	SubstanceType    string         `yaml:"substance_type"`
	ParentMoietyUNII string         `yaml:"parent_moiety_unii"`
	MolecularFormula string         `yaml:"molecular_formula"`
	MolecularWeight  string         `yaml:"molecular_weight"`
	Classes          []string       `yaml:"classes"`
	PKProfile        map[string]any `yaml:"pk_profile"`
	ClinicalFlags    map[string]any `yaml:"clinical_flags"`
}

type SeedClinicalDrug struct {
	RxCUI         string           `yaml:"rxcui"`
	CanonicalName string           `yaml:"canonical_name"`
	DosageForm    string           `yaml:"dosage_form"`
	Route         string           `yaml:"route"`
	IsCombination bool             `yaml:"is_combination"`
	Ingredients   []SeedIngredient `yaml:"ingredients"`
	Products      []SeedProduct    `yaml:"products"`
}

type SeedIngredient struct {
	SubstanceUNII       string `yaml:"substance_unii"`
	BasisOfStrengthUNII string `yaml:"basis_of_strength_unii"`
	NumeratorValue      string `yaml:"numerator_value"`
	NumeratorUCUM       string `yaml:"numerator_ucum"`
	DenominatorValue    string `yaml:"denominator_value"`
	DenominatorUCUM     string `yaml:"denominator_ucum"`
}

type SeedProduct struct {
	CountryCode       string            `yaml:"country_code"`
	BrandName         string            `yaml:"brand_name"`
	IsGeneric         bool              `yaml:"is_generic"`
	ManufacturerName  string            `yaml:"manufacturer_name"`
	RegulatoryAgency  string            `yaml:"regulatory_agency"`
	MarketingStatus   string            `yaml:"marketing_status"`
	ApprovalNumber    string            `yaml:"approval_number"`
	MonographSections map[string]string `yaml:"monograph_sections"`
	Packages          []SeedPackage     `yaml:"packages"`
}

type SeedPackage struct {
	CodeSystem         string `yaml:"code_system"`
	PackageCode        string `yaml:"package_code"`
	RawCode            string `yaml:"raw_code"`
	PackageDescription string `yaml:"package_description"`
}

type DDIRuleFile struct {
	SchemaVersion string        `yaml:"schema_version"`
	Rules         []SeedDDIRule `yaml:"rules"`
}

type SeedDDIRule struct {
	RuleID            string           `yaml:"rule_id" json:"rule_id"`
	RuleKind          string           `yaml:"rule_kind" json:"rule_kind"`
	Severity          string           `yaml:"severity" json:"severity"`
	EvidenceLevel     string           `yaml:"evidence_level" json:"evidence_level"`
	MechanismCategory string           `yaml:"mechanism_category" json:"mechanism_category"`
	Directionality    string           `yaml:"directionality" json:"directionality"`
	MatchSpec         map[string]any   `yaml:"match_spec" json:"match_spec"`
	ClinicalEffects   string           `yaml:"clinical_effects" json:"clinical_effects"`
	Management        string           `yaml:"management" json:"management"`
	Citations         []map[string]any `yaml:"citations" json:"citations,omitempty"`
}

type DosingRuleFile struct {
	SchemaVersion string           `yaml:"schema_version"`
	Rules         []SeedDosingRule `yaml:"rules"`
}

type SeedDosingRule struct {
	RuleID          string           `yaml:"rule_id" json:"rule_id"`
	SubstanceUNII   string           `yaml:"substance_unii" json:"substance_unii,omitempty"`
	SubstanceName   string           `yaml:"substance_name" json:"substance_name,omitempty"`
	Population      string           `yaml:"population" json:"population"`
	IndicationCode  string           `yaml:"indication_code" json:"indication_code,omitempty"`
	IndicationLabel string           `yaml:"indication_label" json:"indication_label"`
	Route           string           `yaml:"route" json:"route"`
	RuleSpec        map[string]any   `yaml:"rule_spec" json:"rule_spec"`
	Citations       []map[string]any `yaml:"citations" json:"citations,omitempty"`
}

type AllergyRuleFile struct {
	SchemaVersion string            `yaml:"schema_version"`
	Rules         []SeedAllergyRule `yaml:"rules"`
}

type SeedAllergyRule struct {
	RuleID            string           `yaml:"rule_id" json:"rule_id"`
	AllergenGroupCode string           `yaml:"allergen_group_code" json:"allergen_group_code"`
	TargetGroupCode   string           `yaml:"target_group_code" json:"target_group_code"`
	Mechanism         string           `yaml:"mechanism" json:"mechanism"`
	RiskLevel         string           `yaml:"risk_level" json:"risk_level"`
	Guidance          string           `yaml:"guidance" json:"guidance"`
	Citations         []map[string]any `yaml:"citations" json:"citations,omitempty"`
}

type PGxRuleFile struct {
	SchemaVersion string        `yaml:"schema_version"`
	Rules         []SeedPGxRule `yaml:"rules"`
}

type SeedPGxRule struct {
	RuleID         string           `yaml:"rule_id" json:"rule_id"`
	Gene           string           `yaml:"gene" json:"gene"`
	Phenotype      string           `yaml:"phenotype" json:"phenotype"`
	SubstanceUNII  string           `yaml:"substance_unii" json:"substance_unii,omitempty"`
	SubstanceName  string           `yaml:"substance_name" json:"substance_name,omitempty"`
	CPICLevel      string           `yaml:"cpic_level" json:"cpic_level"`
	Implications   string           `yaml:"implications" json:"implications"`
	Recommendation string           `yaml:"recommendation" json:"recommendation"`
	Citations      []map[string]any `yaml:"citations" json:"citations,omitempty"`
}

type DuplicationRuleFile struct {
	SchemaVersion string                `yaml:"schema_version"`
	Rules         []SeedDuplicationRule `yaml:"rules"`
}

type SeedDuplicationRule struct {
	RuleID            string           `yaml:"rule_id" json:"rule_id"`
	ClassLabel        string           `yaml:"class_label" json:"class_label"`
	Severity          string           `yaml:"severity" json:"severity"`
	MaxAllowed        int              `yaml:"max_allowed" json:"max_allowed,omitempty"`
	MatchSpec         map[string]any   `yaml:"match_spec" json:"match_spec"`
	ClinicalRationale string           `yaml:"clinical_rationale" json:"clinical_rationale"`
	Management        string           `yaml:"management" json:"management"`
	Citations         []map[string]any `yaml:"citations" json:"citations,omitempty"`
}

type CanadaDPDFile struct {
	SchemaVersion string              `yaml:"schema_version"`
	Source        SeedSource          `yaml:"source"`
	Products      []SeedCanadaProduct `yaml:"products"`
}

type SeedCanadaProduct struct {
	RxCUI            string        `yaml:"rxcui"`
	CountryCode      string        `yaml:"country_code"`
	BrandName        string        `yaml:"brand_name"`
	IsGeneric        bool          `yaml:"is_generic"`
	ManufacturerName string        `yaml:"manufacturer_name"`
	RegulatoryAgency string        `yaml:"regulatory_agency"`
	MarketingStatus  string        `yaml:"marketing_status"`
	ApprovalNumber   string        `yaml:"approval_number"`
	Packages         []SeedPackage `yaml:"packages"`
}

type SeedOptions struct {
	SeedPath             string
	RulesDir             string
	ExtraRulesDirs       []string
	RuleBundlePaths      []string
	DDIRulesPath         string
	DosingRulesPath      string
	AllergyRulesPath     string
	PGxRulesPath         string
	DuplicationRulesPath string
	CPICTablePath        string
	ExtraRuleLoaders     []RulePackLoader
	CanadaDPDPath        string
	VersionID            string
	Verify               bool
	Publish              bool
}

type SeedSummary struct {
	VersionID             string
	SubstancesCount       int
	DrugsCount            int
	ProductsCount         int
	DDIRulesCount         int
	DosingRulesCount      int
	AllergyRuleCount      int
	PGxRulesCount         int
	DuplicationRulesCount int
	RulesSkippedUnmatched int
	VerifiedChecks        int
	Published             bool
}

type curatedSeedState struct {
	versionID          string
	classKeyToID       map[string]uuid.UUID
	uniiToID           map[string]uuid.UUID
	innToID            map[string]uuid.UUID
	curatedSubIDs      map[uuid.UUID]struct{}
	rxcuiToID          map[string]uuid.UUID
	crossBorderKeyToID map[string]uuid.UUID
	seenExtCodes       map[string]struct{}
	summary            SeedSummary
}

func extCodeDedupKey(sys, val, entityType string, entityID uuid.UUID) string {
	return sys + "|" + val + "|" + entityType + "|" + entityID.String()
}

// RunSeed ingests the curated clinical seed + YAML DDI rules into a new immutable dataset snapshot
// and optionally activates it atomically inside a single PostgreSQL transaction.
func RunSeed(ctx context.Context, pool *pgxpool.Pool, opts SeedOptions) (*SeedSummary, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := sqlcgen.New(tx)
	state, err := seedCuratedIntoTx(ctx, q, opts)
	if err != nil {
		return nil, err
	}

	// Stage all configured clinical rule packs (YAML packs + optional open CPIC + commercial loaders).
	ruleCounts, err := stageClinicalRulesIntoTx(ctx, q, state, opts)
	if err != nil {
		return nil, err
	}
	state.summary.DDIRulesCount = ruleCounts.ddiCount
	state.summary.DosingRulesCount = ruleCounts.dosingCount
	state.summary.AllergyRuleCount = ruleCounts.allergyCount
	state.summary.PGxRulesCount = ruleCounts.pgxCount
	state.summary.DuplicationRulesCount = ruleCounts.duplicationCount
	state.summary.RulesSkippedUnmatched = ruleCounts.skippedUnmatched

	manifestBytes, err := json.Marshal(map[string]any{
		"seed_tag":                "seed-v1",
		"substances":              state.summary.SubstancesCount,
		"clinical_drugs":          state.summary.DrugsCount,
		"products":                state.summary.ProductsCount,
		"ddi_rules":               state.summary.DDIRulesCount,
		"dosing_rules":            state.summary.DosingRulesCount,
		"allergy_rules":           state.summary.AllergyRuleCount,
		"pgx_rules":               state.summary.PGxRulesCount,
		"duplication_rules":       state.summary.DuplicationRulesCount,
		"rules_skipped_unmatched": state.summary.RulesSkippedUnmatched,
		"loaded_at_utc":           time.Now().UTC().Format(time.RFC3339),
	})
	if err == nil {
		_ = q.UpdateDatasetVersionManifest(ctx, sqlcgen.UpdateDatasetVersionManifestParams{
			VersionID: state.versionID,
			Manifest:  manifestBytes,
		})
	}

	if err := q.RefreshClinicalDrugSearchDocuments(ctx, state.versionID); err != nil {
		return nil, fmt.Errorf("refresh clinical drug search documents: %w", err)
	}

	// 6. Clinical Verification Gate (blocks atomic promotion if any golden clinical check fails)
	if opts.Verify {
		report, err := VerifySnapshot(ctx, q, state.versionID)
		if err != nil {
			return nil, fmt.Errorf("clinical verification gate failed: %w", err)
		}
		state.summary.VerifiedChecks = report.ChecksPassed
	}

	// 7. Atomic snapshot publish (if requested)
	if opts.Publish {
		if err := q.ArchiveActiveDatasetVersions(ctx); err != nil {
			return nil, fmt.Errorf("archive previous active version: %w", err)
		}
		if _, err := q.ActivateDatasetVersion(ctx, state.versionID); err != nil {
			return nil, fmt.Errorf("activate dataset version %s: %w", state.versionID, err)
		}
		state.summary.Published = true
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit seed tx: %w", err)
	}
	return &state.summary, nil
}

// seedCuratedIntoTx loads curated substances, clinical drugs, and US/CA products into an active
// staging transaction and returns dedup maps for bulk overlays and clinical rule staging.
func seedCuratedIntoTx(ctx context.Context, q *sqlcgen.Queries, opts SeedOptions) (*curatedSeedState, error) {
	rawSeed, err := os.ReadFile(opts.SeedPath)
	if err != nil {
		return nil, fmt.Errorf("read seed file %s: %w", opts.SeedPath, err)
	}
	var seed SeedFile
	if err := yaml.Unmarshal(rawSeed, &seed); err != nil {
		return nil, fmt.Errorf("parse seed yaml: %w", err)
	}

	var canadaDPD CanadaDPDFile
	if opts.CanadaDPDPath != "" {
		rawCA, err := os.ReadFile(opts.CanadaDPDPath)
		if err != nil {
			return nil, fmt.Errorf("read canada dpd seed %s: %w", opts.CanadaDPDPath, err)
		}
		if err := yaml.Unmarshal(rawCA, &canadaDPD); err != nil {
			return nil, fmt.Errorf("parse canada dpd yaml: %w", err)
		}
	}

	versionID := opts.VersionID
	if versionID == "" {
		versionID = fmt.Sprintf("%s-%s", time.Now().UTC().Format("2006.01.02-150405"), seed.DatasetTag)
	}

	// 1. Upsert provenance sources
	sources := append([]SeedSource{}, seed.Sources...)
	if canadaDPD.Source.SourceID != "" {
		sources = append(sources, canadaDPD.Source)
	}
	for _, s := range sources {
		if err := q.UpsertProvenanceSource(ctx, sqlcgen.UpsertProvenanceSourceParams{
			SourceID:    s.SourceID,
			Name:        s.Name,
			Authority:   s.Authority,
			LicenseType: s.LicenseType,
			HomepageUrl: s.HomepageURL,
		}); err != nil {
			return nil, fmt.Errorf("upsert provenance source %s: %w", s.SourceID, err)
		}
	}

	manifestBytes, err := json.Marshal(map[string]any{
		"seed_tag":        seed.DatasetTag,
		"substances":      len(seed.Substances),
		"clinical_drugs":  len(seed.ClinicalDrugs),
		"canada_products": len(canadaDPD.Products),
		"loaded_at_utc":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}

	if _, err := q.CreateDatasetVersion(ctx, sqlcgen.CreateDatasetVersionParams{
		VersionID: versionID,
		Status:    "staging",
		Manifest:  manifestBytes,
	}); err != nil {
		return nil, fmt.Errorf("create dataset version %s: %w", versionID, err)
	}

	// 2. Insert pharmacologic/structural classes
	classKeyToID := make(map[string]uuid.UUID, len(seed.PharmClasses))
	for _, pc := range seed.PharmClasses {
		cid := deterministicUUID(versionID, "class", pc.System+":"+pc.Code)
		if err := q.InsertPharmClass(ctx, sqlcgen.InsertPharmClassParams{
			ClassID:          cid,
			DatasetVersionID: versionID,
			System:           pc.System,
			Code:             pc.Code,
			Name:             pc.Name,
		}); err != nil {
			return nil, fmt.Errorf("insert pharm class %s:%s: %w", pc.System, pc.Code, err)
		}
		classKeyToID[pc.System+":"+pc.Code] = cid
	}

	// 3. Insert substances (moieties first so parent_moiety_id FK resolves cleanly)
	uniiToID := make(map[string]uuid.UUID, len(seed.Substances))
	innToID := make(map[string]uuid.UUID, len(seed.Substances))
	seenExtCodes := make(map[string]struct{}, 256)
	trackExtCode := func(sys, val, entityType string, entityID uuid.UUID, primary bool) error {
		k := extCodeDedupKey(sys, val, entityType, entityID)
		if _, exists := seenExtCodes[k]; exists {
			return nil
		}
		seenExtCodes[k] = struct{}{}
		return q.InsertExternalCode(ctx, sqlcgen.InsertExternalCodeParams{
			DatasetVersionID: versionID,
			CodeSystem:       sys,
			CodeValue:        val,
			EntityType:       entityType,
			EntityID:         entityID,
			IsPrimary:        primary,
		})
	}
	for _, pass := range []bool{true, false} {
		for _, sub := range seed.Substances {
			isMoiety := sub.ParentMoietyUNII == ""
			if isMoiety != pass {
				continue
			}

			sid := deterministicUUID(versionID, "substance", sub.UNII)
			var parentID uuid.NullUUID
			if sub.ParentMoietyUNII != "" {
				pid, ok := uniiToID[sub.ParentMoietyUNII]
				if !ok {
					return nil, fmt.Errorf("parent moiety UNII %s not found for %s", sub.ParentMoietyUNII, sub.UNII)
				}
				parentID = uuid.NullUUID{UUID: pid, Valid: true}
			}

			var mw decimal.NullDecimal
			if sub.MolecularWeight != "" {
				d, err := decimal.NewFromString(sub.MolecularWeight)
				if err != nil {
					return nil, fmt.Errorf("invalid molecular_weight for %s: %w", sub.UNII, err)
				}
				mw = decimal.NullDecimal{Decimal: d, Valid: true}
			}

			pkJSON, _ := json.Marshal(nonNilMap(sub.PKProfile))
			flagsJSON, _ := json.Marshal(nonNilMap(sub.ClinicalFlags))
			provJSON, _ := json.Marshal(map[string]any{"source": "CURATED_RULES", "reference": "RXNORM/OPENFDA"})

			if err := q.InsertSubstance(ctx, sqlcgen.InsertSubstanceParams{
				SubstanceID:      sid,
				DatasetVersionID: versionID,
				Unii:             toPgText(sub.UNII),
				CasNumber:        toPgText(sub.CASNumber),
				InnName:          sub.INNName,
				DisplayName:      sub.DisplayName,
				SubstanceType:    sub.SubstanceType,
				ParentMoietyID:   parentID,
				MolecularFormula: toPgText(sub.MolecularFormula),
				MolecularWeight:  mw,
				PkProfile:        pkJSON,
				ClinicalFlags:    flagsJSON,
				Provenance:       provJSON,
			}); err != nil {
				return nil, fmt.Errorf("insert substance %s: %w", sub.INNName, err)
			}

			uniiToID[sub.UNII] = sid
			innToID[strings.ToLower(strings.TrimSpace(sub.INNName))] = sid

			// Register UNII in external_codes crosswalk
			if err := trackExtCode("UNII", sub.UNII, "substance", sid, true); err != nil {
				return nil, fmt.Errorf("insert UNII crosswalk %s: %w", sub.UNII, err)
			}

			// Link pharmacologic & R1 side-chain classes
			for _, clsKey := range sub.Classes {
				cid, ok := classKeyToID[clsKey]
				if !ok {
					return nil, fmt.Errorf("unknown pharm class %s on substance %s", clsKey, sub.INNName)
				}
				if err := q.LinkSubstanceClass(ctx, sqlcgen.LinkSubstanceClassParams{
					SubstanceID: sid,
					ClassID:     cid,
				}); err != nil {
					return nil, fmt.Errorf("link class %s to %s: %w", clsKey, sub.INNName, err)
				}
				if strings.HasPrefix(clsKey, "WHO_ATC:") {
					atcCode := strings.TrimPrefix(clsKey, "WHO_ATC:")
					if err := trackExtCode("ATC", atcCode, "substance", sid, false); err != nil {
						return nil, fmt.Errorf("insert ATC crosswalk %s: %w", atcCode, err)
					}
				}
			}
		}
	}

	// 4. Insert clinical drugs, M:N ingredients, marketed products & packages
	productsCount := 0
	rxcuiToID := make(map[string]uuid.UUID, len(seed.ClinicalDrugs))
	crossBorderKeyToID := make(map[string]uuid.UUID, len(seed.ClinicalDrugs))
	for _, cd := range seed.ClinicalDrugs {
		cdID := deterministicUUID(versionID, "clinical_drug", cd.RxCUI)
		rxcuiToID[cd.RxCUI] = cdID
		provJSON, _ := json.Marshal(map[string]any{"source": "RXNORM", "rxcui": cd.RxCUI})

		if err := q.InsertClinicalDrug(ctx, sqlcgen.InsertClinicalDrugParams{
			ClinicalDrugID:   cdID,
			DatasetVersionID: versionID,
			Rxcui:            toPgText(cd.RxCUI),
			CanonicalName:    cd.CanonicalName,
			DosageForm:       cd.DosageForm,
			Route:            strings.ToUpper(cd.Route),
			IsCombination:    cd.IsCombination,
			Provenance:       provJSON,
		}); err != nil {
			return nil, fmt.Errorf("insert clinical drug %s: %w", cd.CanonicalName, err)
		}

		if err := trackExtCode("RXNORM", cd.RxCUI, "clinical_drug", cdID, true); err != nil {
			return nil, fmt.Errorf("insert RXNORM crosswalk %s: %w", cd.RxCUI, err)
		}

		var cbParts []string
		for _, ing := range cd.Ingredients {
			sid, ok := uniiToID[ing.SubstanceUNII]
			if !ok {
				return nil, fmt.Errorf("ingredient UNII %s not found for drug %s", ing.SubstanceUNII, cd.CanonicalName)
			}
			var bosID uuid.NullUUID
			if ing.BasisOfStrengthUNII != "" {
				bid, ok := uniiToID[ing.BasisOfStrengthUNII]
				if !ok {
					return nil, fmt.Errorf("basis_of_strength UNII %s not found", ing.BasisOfStrengthUNII)
				}
				bosID = uuid.NullUUID{UUID: bid, Valid: true}
			}
			numVal, err := decimal.NewFromString(ing.NumeratorValue)
			if err != nil {
				return nil, fmt.Errorf("invalid numerator_value %s: %w", ing.NumeratorValue, err)
			}
			denVal := decimal.NewFromInt(1)
			if ing.DenominatorValue != "" {
				denVal, err = decimal.NewFromString(ing.DenominatorValue)
				if err != nil {
					return nil, fmt.Errorf("invalid denominator_value %s: %w", ing.DenominatorValue, err)
				}
			}
			denUCUM := ing.DenominatorUCUM
			if denUCUM == "" {
				denUCUM = "1"
			}

			if err := q.InsertClinicalDrugIngredient(ctx, sqlcgen.InsertClinicalDrugIngredientParams{
				ClinicalDrugID:             cdID,
				SubstanceID:                sid,
				BasisOfStrengthSubstanceID: bosID,
				NumeratorValue:             numVal,
				NumeratorUcum:              ing.NumeratorUCUM,
				DenominatorValue:           denVal,
				DenominatorUcum:            denUCUM,
			}); err != nil {
				return nil, fmt.Errorf("insert ingredient for %s: %w", cd.CanonicalName, err)
			}
			cbParts = append(cbParts, fmt.Sprintf("%s=%s:%s/%s:%s",
				sid.String(),
				numVal.String(), terminology.NormalizeUCUMUnit(ing.NumeratorUCUM),
				denVal.String(), terminology.NormalizeUCUMUnit(denUCUM),
			))
		}
		if len(cbParts) > 0 {
			crossBorderKeyToID[buildCrossBorderKey(cbParts, cd.DosageForm, cd.Route)] = cdID
		}

		for _, p := range cd.Products {
			pid := deterministicUUID(versionID, "product", cd.RxCUI+":"+p.CountryCode+":"+p.BrandName)
			monographJSON, _ := json.Marshal(nonNilStringMap(p.MonographSections))
			pProvJSON, _ := json.Marshal(map[string]any{"source": "OPENFDA_NDC", "agency": p.RegulatoryAgency})

			if err := q.InsertProduct(ctx, sqlcgen.InsertProductParams{
				ProductID:         pid,
				DatasetVersionID:  versionID,
				ClinicalDrugID:    cdID,
				CountryCode:       strings.ToUpper(p.CountryCode),
				BrandName:         p.BrandName,
				IsGeneric:         p.IsGeneric,
				ManufacturerName:  toPgText(p.ManufacturerName),
				RegulatoryAgency:  p.RegulatoryAgency,
				MarketingStatus:   p.MarketingStatus,
				ApprovalNumber:    toPgText(p.ApprovalNumber),
				ImprintData:       []byte("{}"),
				MonographSections: monographJSON,
				Provenance:        pProvJSON,
			}); err != nil {
				return nil, fmt.Errorf("insert product %s: %w", p.BrandName, err)
			}
			productsCount++

			for _, pkg := range p.Packages {
				normCode := pkg.PackageCode
				if pkg.CodeSystem == "NDC" && pkg.RawCode != "" {
					if normalized, err := terminology.NormalizeNDC(pkg.RawCode); err == nil {
						normCode = normalized
					}
				}
				pkgID := deterministicUUID(versionID, "package", pkg.CodeSystem+":"+normCode)
				if err := q.InsertProductPackage(ctx, sqlcgen.InsertProductPackageParams{
					PackageID:          pkgID,
					ProductID:          pid,
					CodeSystem:         pkg.CodeSystem,
					PackageCode:        normCode,
					RawCode:            pkg.RawCode,
					PackageDescription: toPgText(pkg.PackageDescription),
				}); err != nil {
					return nil, fmt.Errorf("insert package %s: %w", normCode, err)
				}
				// Crosswalk NDC -> clinical_drug AND product for direct CDS & terminology resolution
				if err := trackExtCode(pkg.CodeSystem, normCode, "clinical_drug", cdID, true); err != nil {
					return nil, fmt.Errorf("insert package crosswalk %s: %w", normCode, err)
				}
				if err := trackExtCode(pkg.CodeSystem, normCode, "product", pid, false); err != nil {
					return nil, fmt.Errorf("insert product crosswalk %s: %w", normCode, err)
				}
			}
		}
	}

	// 4b. Multi-region proof: link Health Canada DPD (DIN) marketed products onto canonical clinical_drugs
	for _, cp := range canadaDPD.Products {
		cdID, ok := rxcuiToID[cp.RxCUI]
		if !ok {
			return nil, fmt.Errorf("canada product %s references unknown rxcui %s", cp.BrandName, cp.RxCUI)
		}
		pid := deterministicUUID(versionID, "product", cp.RxCUI+":"+cp.CountryCode+":"+cp.ApprovalNumber)
		provJSON, _ := json.Marshal(map[string]any{"source": "HEALTH_CANADA_DPD", "din": cp.ApprovalNumber})

		if err := q.InsertProduct(ctx, sqlcgen.InsertProductParams{
			ProductID:         pid,
			DatasetVersionID:  versionID,
			ClinicalDrugID:    cdID,
			CountryCode:       strings.ToUpper(cp.CountryCode),
			BrandName:         cp.BrandName,
			IsGeneric:         cp.IsGeneric,
			ManufacturerName:  toPgText(cp.ManufacturerName),
			RegulatoryAgency:  cp.RegulatoryAgency,
			MarketingStatus:   cp.MarketingStatus,
			ApprovalNumber:    toPgText(cp.ApprovalNumber),
			ImprintData:       []byte("{}"),
			MonographSections: []byte("{}"),
			Provenance:        provJSON,
		}); err != nil {
			return nil, fmt.Errorf("insert canada product %s: %w", cp.BrandName, err)
		}
		productsCount++

		for _, pkg := range cp.Packages {
			pkgID := deterministicUUID(versionID, "package", pkg.CodeSystem+":"+pkg.PackageCode)
			if err := q.InsertProductPackage(ctx, sqlcgen.InsertProductPackageParams{
				PackageID:          pkgID,
				ProductID:          pid,
				CodeSystem:         pkg.CodeSystem,
				PackageCode:        pkg.PackageCode,
				RawCode:            pkg.RawCode,
				PackageDescription: toPgText(pkg.PackageDescription),
			}); err != nil {
				return nil, fmt.Errorf("insert canada package %s: %w", pkg.PackageCode, err)
			}
			if err := trackExtCode(pkg.CodeSystem, pkg.PackageCode, "clinical_drug", cdID, true); err != nil {
				return nil, fmt.Errorf("insert canada DIN crosswalk %s: %w", pkg.PackageCode, err)
			}
			if err := trackExtCode(pkg.CodeSystem, pkg.PackageCode, "product", pid, false); err != nil {
				return nil, fmt.Errorf("insert canada product crosswalk %s: %w", pkg.PackageCode, err)
			}
		}
	}

	// 5. Mark pharmacist-curated seed substances as fully CDS-screened
	curatedSubIDs := make([]uuid.UUID, 0, len(uniiToID))
	curatedSubSet := make(map[uuid.UUID]struct{}, len(uniiToID))
	for _, sid := range uniiToID {
		curatedSubIDs = append(curatedSubIDs, sid)
		curatedSubSet[sid] = struct{}{}
	}
	if len(curatedSubIDs) > 0 {
		if err := q.SetSubstancesCoverage(ctx, sqlcgen.SetSubstancesCoverageParams{
			CdsCoverage:      "full",
			DatasetVersionID: versionID,
			SubstanceIds:     curatedSubIDs,
		}); err != nil {
			return nil, fmt.Errorf("set curated substance cds_coverage: %w", err)
		}
	}

	return &curatedSeedState{
		versionID:          versionID,
		classKeyToID:       classKeyToID,
		uniiToID:           uniiToID,
		innToID:            innToID,
		curatedSubIDs:      curatedSubSet,
		rxcuiToID:          rxcuiToID,
		crossBorderKeyToID: crossBorderKeyToID,
		seenExtCodes:       seenExtCodes,
		summary: SeedSummary{
			VersionID:       versionID,
			SubstancesCount: len(seed.Substances),
			DrugsCount:      len(seed.ClinicalDrugs),
			ProductsCount:   productsCount,
		},
	}, nil
}

type stagedRuleCounts struct {
	ddiCount         int
	dosingCount      int
	allergyCount     int
	pgxCount         int
	duplicationCount int
	skippedUnmatched int
	bulkCoveredSubs  int
}

// stageClinicalRulesIntoTx loads all configured RulePackLoaders (base YAML packs, layered extra
// rule directories, optional CPIC CSV/TSV, runtime JSON/YAML RuleBundles, and Go commercial loaders),
// inserts matching rules into the staging transaction, and upgrades newly covered bulk substances
// from catalog_only to partial coverage.
func stageClinicalRulesIntoTx(ctx context.Context, q *sqlcgen.Queries, state *curatedSeedState, opts SeedOptions) (stagedRuleCounts, error) {
	var counts stagedRuleCounts

	loaders := []RulePackLoader{
		YAMLRulePackLoader{
			RulesDir:             opts.RulesDir,
			DDIRulesPath:         opts.DDIRulesPath,
			DosingRulesPath:      opts.DosingRulesPath,
			AllergyRulesPath:     opts.AllergyRulesPath,
			PGxRulesPath:         opts.PGxRulesPath,
			DuplicationRulesPath: opts.DuplicationRulesPath,
		},
	}
	for _, extraDir := range opts.ExtraRulesDirs {
		if clean := strings.TrimSpace(extraDir); clean != "" {
			loaders = append(loaders, YAMLRulePackLoader{RulesDir: clean})
		}
	}
	if strings.TrimSpace(opts.CPICTablePath) != "" {
		loaders = append(loaders, CPICTableRuleLoader{Path: opts.CPICTablePath})
	}
	for _, bundlePath := range opts.RuleBundlePaths {
		if clean := strings.TrimSpace(bundlePath); clean != "" {
			loaders = append(loaders, BundleFileRuleLoader{Path: clean})
		}
	}
	loaders = append(loaders, opts.ExtraRuleLoaders...)

	bundle, err := (CompositeRuleLoader{Loaders: loaders}).Load(ctx)
	if err != nil {
		return counts, fmt.Errorf("load clinical rule packs: %w", err)
	}

	// Track bulk substances newly covered by dosing/PGx rules so they upgrade from catalog_only -> partial.
	newlyCoveredBulkSet := map[uuid.UUID]struct{}{}
	resolveRuleSubstance := func(unii, name string) (uuid.UUID, bool) {
		if u := strings.ToUpper(strings.TrimSpace(unii)); u != "" {
			if sid, ok := state.uniiToID[u]; ok {
				return sid, true
			}
		}
		if n := normalizeIngredientKey(name); n != "" {
			if sid, ok := state.innToID[n]; ok {
				return sid, true
			}
		}
		return uuid.Nil, false
	}

	// 1. Insert DDI rules (matched dynamically by UNII/ATC/route, independent of substance FKs).
	for _, r := range bundle.DDIRules {
		matchJSON, err := json.Marshal(r.MatchSpec)
		if err != nil {
			return counts, fmt.Errorf("marshal match_spec for %s: %w", r.RuleID, err)
		}
		citJSON, err := json.Marshal(r.Citations)
		if err != nil {
			return counts, fmt.Errorf("marshal citations for %s: %w", r.RuleID, err)
		}
		if err := q.InsertInteractionRule(ctx, sqlcgen.InsertInteractionRuleParams{
			RuleID:            r.RuleID,
			DatasetVersionID:  state.versionID,
			RuleKind:          r.RuleKind,
			Severity:          r.Severity,
			EvidenceLevel:     r.EvidenceLevel,
			MechanismCategory: r.MechanismCategory,
			Directionality:    r.Directionality,
			MatchSpec:         matchJSON,
			ClinicalEffects:   strings.TrimSpace(r.ClinicalEffects),
			Management:        strings.TrimSpace(r.Management),
			Citations:         citJSON,
		}); err != nil {
			return counts, fmt.Errorf("insert interaction rule %s: %w", r.RuleID, err)
		}
		counts.ddiCount++
	}

	// 2. Insert dosing rules (bind to any matching curated or bulk substance by UNII or normalized INN).
	for _, r := range bundle.DosingRules {
		sid, ok := resolveRuleSubstance(r.SubstanceUNII, r.SubstanceName)
		if !ok {
			counts.skippedUnmatched++
			continue
		}
		specJSON, err := json.Marshal(r.RuleSpec)
		if err != nil {
			return counts, fmt.Errorf("marshal dosing rule_spec %s: %w", r.RuleID, err)
		}
		citJSON, err := json.Marshal(r.Citations)
		if err != nil {
			return counts, fmt.Errorf("marshal dosing citations %s: %w", r.RuleID, err)
		}
		if err := q.InsertDosingRule(ctx, sqlcgen.InsertDosingRuleParams{
			RuleID:           r.RuleID,
			DatasetVersionID: state.versionID,
			SubstanceID:      sid,
			Population:       r.Population,
			IndicationCode:   toPgText(r.IndicationCode),
			IndicationLabel:  r.IndicationLabel,
			Route:            strings.ToUpper(r.Route),
			RuleSpec:         specJSON,
			Citations:        citJSON,
		}); err != nil {
			return counts, fmt.Errorf("insert dosing rule %s: %w", r.RuleID, err)
		}
		counts.dosingCount++
		if _, isCurated := state.curatedSubIDs[sid]; !isCurated {
			newlyCoveredBulkSet[sid] = struct{}{}
		}
	}

	// 3. Insert allergy cross-reactivity rules.
	for _, r := range bundle.AllergyRules {
		citJSON, err := json.Marshal(r.Citations)
		if err != nil {
			return counts, fmt.Errorf("marshal allergy citations %s: %w", r.RuleID, err)
		}
		if err := q.InsertAllergyRule(ctx, sqlcgen.InsertAllergyRuleParams{
			RuleID:            r.RuleID,
			DatasetVersionID:  state.versionID,
			AllergenGroupCode: r.AllergenGroupCode,
			TargetGroupCode:   r.TargetGroupCode,
			Mechanism:         r.Mechanism,
			RiskLevel:         r.RiskLevel,
			Guidance:          strings.TrimSpace(r.Guidance),
			Citations:         citJSON,
		}); err != nil {
			return counts, fmt.Errorf("insert allergy rule %s: %w", r.RuleID, err)
		}
		counts.allergyCount++
	}

	// 4. Insert CPIC / pharmacogenomics rules.
	for _, r := range bundle.PGxRules {
		sid, ok := resolveRuleSubstance(r.SubstanceUNII, r.SubstanceName)
		if !ok {
			counts.skippedUnmatched++
			continue
		}
		citJSON, err := json.Marshal(r.Citations)
		if err != nil {
			return counts, fmt.Errorf("marshal pgx citations %s: %w", r.RuleID, err)
		}
		if err := q.InsertPGxRule(ctx, sqlcgen.InsertPGxRuleParams{
			RuleID:           r.RuleID,
			DatasetVersionID: state.versionID,
			Gene:             strings.ToUpper(r.Gene),
			Phenotype:        r.Phenotype,
			SubstanceID:      sid,
			CpicLevel:        strings.ToUpper(r.CPICLevel),
			Recommendation:   strings.TrimSpace(r.Recommendation),
			Implications:     strings.TrimSpace(r.Implications),
			Citations:        citJSON,
		}); err != nil {
			return counts, fmt.Errorf("insert pgx rule %s: %w", r.RuleID, err)
		}
		counts.pgxCount++
		if _, isCurated := state.curatedSubIDs[sid]; !isCurated {
			newlyCoveredBulkSet[sid] = struct{}{}
		}
	}

	// 5. Insert therapeutic duplication rules (matched dynamically by ATC/UNII/INN; does not upgrade catalog_only).
	for _, r := range bundle.DuplicationRules {
		matchJSON, err := json.Marshal(r.MatchSpec)
		if err != nil {
			return counts, fmt.Errorf("marshal duplication match_spec %s: %w", r.RuleID, err)
		}
		citJSON, err := json.Marshal(r.Citations)
		if err != nil {
			return counts, fmt.Errorf("marshal duplication citations %s: %w", r.RuleID, err)
		}
		maxAllowed := int16(r.MaxAllowed)
		if maxAllowed < 1 {
			maxAllowed = 1
		}
		if err := q.InsertDuplicationRule(ctx, sqlcgen.InsertDuplicationRuleParams{
			RuleID:            r.RuleID,
			DatasetVersionID:  state.versionID,
			ClassLabel:        strings.TrimSpace(r.ClassLabel),
			Severity:          r.Severity,
			MaxAllowed:        maxAllowed,
			MatchSpec:         matchJSON,
			ClinicalRationale: strings.TrimSpace(r.ClinicalRationale),
			Management:        strings.TrimSpace(r.Management),
			Citations:         citJSON,
		}); err != nil {
			return counts, fmt.Errorf("insert duplication rule %s: %w", r.RuleID, err)
		}
		counts.duplicationCount++
	}

	if len(newlyCoveredBulkSet) > 0 {
		ids := make([]uuid.UUID, 0, len(newlyCoveredBulkSet))
		for sid := range newlyCoveredBulkSet {
			ids = append(ids, sid)
		}
		if err := q.SetSubstancesCoverage(ctx, sqlcgen.SetSubstancesCoverageParams{
			CdsCoverage:      "partial",
			DatasetVersionID: state.versionID,
			SubstanceIds:     ids,
		}); err != nil {
			return counts, fmt.Errorf("upgrade bulk substance cds_coverage: %w", err)
		}
		counts.bulkCoveredSubs = len(ids)
	}

	return counts, nil
}

func deterministicUUID(version, kind, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(version+"|"+kind+"|"+key))
}

func toPgText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func nonNilStringMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
