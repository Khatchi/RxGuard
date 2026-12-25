package rxguard

import (
	"encoding/json"
	"strings"
	"time"
)

// HealthStatus is returned by GET /healthz.
type HealthStatus struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version,omitempty"`
}

// ReadinessStatus is returned by GET /readyz.
type ReadinessStatus struct {
	Status string `json:"status"`
}

// ProvenanceSource identifies an upstream regulatory or clinical data source.
type ProvenanceSource struct {
	SourceID    string `json:"source_id"`
	Name        string `json:"name"`
	Authority   string `json:"authority"`
	LicenseType string `json:"license_type"`
	HomepageURL string `json:"homepage_url"`
}

// DatasetInfo is returned by GET /v1/datasets/current.
type DatasetInfo struct {
	VersionID   string             `json:"version_id"`
	Status      string             `json:"status"`
	PublishedAt *time.Time         `json:"published_at,omitempty"`
	Manifest    json.RawMessage    `json:"manifest"`
	Sources     []ProvenanceSource `json:"sources"`
}

// SearchOptions configures GET /v1/drugs/search query filters.
type SearchOptions struct {
	Query       string
	Route       string
	CountryCode string
	ATCPrefix   string
	Limit       int
	Offset      int
}

// SearchDrugItem represents a single clinical drug match from GET /v1/drugs/search.
type SearchDrugItem struct {
	ClinicalDrugID string  `json:"clinical_drug_id"`
	RxCUI          string  `json:"rxcui"`
	CanonicalName  string  `json:"canonical_name"`
	DosageForm     string  `json:"dosage_form"`
	Route          string  `json:"route"`
	IsCombination  bool    `json:"is_combination"`
	RelevanceScore float32 `json:"relevance_score"`
}

// SearchResult is returned by GET /v1/drugs/search.
type SearchResult struct {
	DatasetVersion string           `json:"dataset_version"`
	Limit          int              `json:"limit"`
	Offset         int              `json:"offset"`
	Count          int              `json:"count"`
	Items          []SearchDrugItem `json:"items"`
}

// DrugLookupOptions controls optional expansion flags for GET /v1/drugs/{id} and /v1/drugs/rxcui/{rxcui}.
type DrugLookupOptions struct {
	IncludeIngredients bool
	IncludeProducts    bool
	IncludeMonograph   bool
	CountryCode        string
	ProductsLimit      int
}

// DrugIngredient describes one active ingredient of a canonical clinical drug.
type DrugIngredient struct {
	SubstanceID         string `json:"substance_id"`
	UNII                string `json:"unii,omitempty"`
	INNName             string `json:"inn_name"`
	DisplayName         string `json:"display_name"`
	SubstanceType       string `json:"substance_type"`
	CDSCoverage         string `json:"cds_coverage"`
	BasisOfStrengthName string `json:"basis_of_strength_name,omitempty"`
	NumeratorValue      string `json:"numerator_value"`
	NumeratorUCUM       string `json:"numerator_ucum"`
	DenominatorValue    string `json:"denominator_value"`
	DenominatorUCUM     string `json:"denominator_ucum"`
}

// ProductPackage describes one packaged NDC/DIN/AMPP code for a marketed product.
type ProductPackage struct {
	PackageID          string `json:"package_id"`
	ProductID          string `json:"product_id"`
	CodeSystem         string `json:"code_system"`
	PackageCode        string `json:"package_code"`
	RawCode            string `json:"raw_code"`
	PackageDescription string `json:"package_description"`
}

// ProductDetail describes one country-specific marketed drug product.
type ProductDetail struct {
	ProductID         string           `json:"product_id"`
	CountryCode       string           `json:"country_code"`
	BrandName         string           `json:"brand_name"`
	IsGeneric         bool             `json:"is_generic"`
	ManufacturerName  string           `json:"manufacturer_name,omitempty"`
	RegulatoryAgency  string           `json:"regulatory_agency"`
	MarketingStatus   string           `json:"marketing_status"`
	ApprovalNumber    string           `json:"approval_number,omitempty"`
	MonographSections json.RawMessage  `json:"monograph_sections,omitempty"`
	Packages          []ProductPackage `json:"packages"`
}

// DrugDetail is returned by GET /v1/drugs/{id} and GET /v1/drugs/rxcui/{rxcui}.
type DrugDetail struct {
	DatasetVersion string           `json:"dataset_version"`
	ClinicalDrugID string           `json:"clinical_drug_id"`
	RxCUI          string           `json:"rxcui,omitempty"`
	CanonicalName  string           `json:"canonical_name"`
	DosageForm     string           `json:"dosage_form"`
	Route          string           `json:"route"`
	IsCombination  bool             `json:"is_combination"`
	Provenance     json.RawMessage  `json:"provenance"`
	Ingredients    []DrugIngredient `json:"ingredients,omitempty"`
	Products       []ProductDetail  `json:"products,omitempty"`
	TotalProducts  *int64           `json:"total_products,omitempty"`
}

// ProductsOptions configures GET /v1/drugs/{id}/products.
type ProductsOptions struct {
	CountryCode      string
	IncludeMonograph bool
	Limit            int
	Offset           int
}

// DrugProductsPage is returned by GET /v1/drugs/{id}/products.
type DrugProductsPage struct {
	DatasetVersion string          `json:"dataset_version"`
	ClinicalDrugID string          `json:"clinical_drug_id"`
	Total          int64           `json:"total"`
	Limit          int             `json:"limit"`
	Offset         int             `json:"offset"`
	Count          int             `json:"count"`
	Items          []ProductDetail `json:"items"`
}

// SubstanceClass represents one pharmacological classification entry (WHO ATC or R1 side chain).
type SubstanceClass struct {
	ClassID string `json:"class_id"`
	System  string `json:"system"`
	Code    string `json:"code"`
	Name    string `json:"name"`
}

// ChildSalt identifies a salt formulation linked to a parent active moiety.
type ChildSalt struct {
	SubstanceID string `json:"substance_id"`
	UNII        string `json:"unii"`
	INNName     string `json:"inn_name"`
	DisplayName string `json:"display_name"`
}

// SubstanceDetail is returned by GET /v1/substances/{id}.
type SubstanceDetail struct {
	DatasetVersion   string           `json:"dataset_version"`
	SubstanceID      string           `json:"substance_id"`
	UNII             string           `json:"unii,omitempty"`
	CASNumber        string           `json:"cas_number,omitempty"`
	INNName          string           `json:"inn_name"`
	DisplayName      string           `json:"display_name"`
	SubstanceType    string           `json:"substance_type"`
	CDSCoverage      string           `json:"cds_coverage"`
	ParentMoietyID   *string          `json:"parent_moiety_id,omitempty"`
	MolecularFormula string           `json:"molecular_formula,omitempty"`
	MolecularWeight  *string          `json:"molecular_weight,omitempty"`
	PKProfile        json.RawMessage  `json:"pk_profile"`
	ClinicalFlags    json.RawMessage  `json:"clinical_flags"`
	Classes          []SubstanceClass `json:"classes"`
	ChildSalts       []ChildSalt      `json:"child_salts"`
}

// CodeInput identifies a medication or substance code in an external terminology system.
type CodeInput struct {
	System string `json:"system"`
	Code   string `json:"code"`
}

// ExternalCodeMatch maps one external code onto a canonical RxGuard entity UUID.
type ExternalCodeMatch struct {
	CodeSystem string `json:"code_system"`
	CodeValue  string `json:"code_value"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	IsPrimary  bool   `json:"is_primary"`
}

// ResolvedCode groups all canonical matches for one submitted input code.
type ResolvedCode struct {
	System         string              `json:"system"`
	InputCode      string              `json:"input_code"`
	NormalizedCode string              `json:"normalized_code"`
	Matches        []ExternalCodeMatch `json:"matches"`
}

// UnmappedInput reports a submitted code that could not be normalized or found in the active dataset.
type UnmappedInput struct {
	Field  string `json:"field"`
	System string `json:"system"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// ResolveResult is returned by POST /v1/codes/resolve.
type ResolveResult struct {
	DatasetVersion string          `json:"dataset_version"`
	Resolved       []ResolvedCode  `json:"resolved"`
	Unmapped       []UnmappedInput `json:"unmapped"`
}

// Citation identifies primary clinical evidence supporting a CDS alert.
type Citation struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	URL    string `json:"url,omitempty"`
	PMID   string `json:"pmid,omitempty"`
}

// UnscreenedMedication flags a resolved drug whose active substance lacks full curated CDS rules.
type UnscreenedMedication struct {
	InputCode   string `json:"input_code"`
	DisplayName string `json:"display_name"`
	Coverage    string `json:"coverage"`
	Reason      string `json:"reason"`
}

// CoverageSummary summarizes CDS screening completeness across submitted medications.
type CoverageSummary struct {
	ScreenedCount    int `json:"screened_count"`
	PartialCount     int `json:"partial_count"`
	CatalogOnlyCount int `json:"catalog_only_count"`
	UnmappedCount    int `json:"unmapped_count"`
}

// PatientInput supplies de-identified anthropometric and renal parameters for CDS calculations.
type PatientInput struct {
	AgeYears           int    `json:"age_years"`
	Sex                string `json:"sex"`
	WeightKg           string `json:"weight_kg"`
	HeightCm           string `json:"height_cm"`
	SerumCreatinineMgD string `json:"serum_creatinine_mg_dl,omitempty"`
}

// CalculatedMetric holds an exact decimal metric value, unit, and transparent clinical formula.
type CalculatedMetric struct {
	Value   string `json:"value"`
	Unit    string `json:"unit"`
	Formula string `json:"formula"`
}

// PatientMetrics contains computed IBW, AdjBW, BSA, Cockcroft-Gault CrCl, and CKD-EPI 2021 eGFR.
type PatientMetrics struct {
	ABWKg    string            `json:"abw_kg"`
	IBWKg    string            `json:"ibw_kg"`
	AdjBWKg  string            `json:"adjbw_kg"`
	BSAM2    string            `json:"bsa_m2"`
	CrCl     *CalculatedMetric `json:"crcl_ml_min,omitempty"`
	EGFR     *CalculatedMetric `json:"egfr_ml_min_1_73m2,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
}

// MetricsResponse is returned by POST /v1/cds/metrics/calculate.
type MetricsResponse struct {
	PatientMetrics *PatientMetrics `json:"patient_metrics"`
	Disclaimer     string          `json:"disclaimer"`
}

// PrescribedDose represents an optional medication order dose for dosing safety evaluation.
type PrescribedDose struct {
	Value     string `json:"value"`
	UCUM      string `json:"ucum"`
	Frequency string `json:"frequency"`
}

// MedicationInput represents one medication entry in CDS requests.
type MedicationInput struct {
	System string          `json:"system"`
	Code   string          `json:"code"`
	Dose   *PrescribedDose `json:"dose,omitempty"`
}

// AllergyInput represents one patient allergen history entry.
type AllergyInput struct {
	System       string `json:"system"`
	Code         string `json:"code"`
	ReactionType string `json:"reaction_type,omitempty"`
}

// GenotypeInput represents one pharmacogenomic gene/phenotype pair.
type GenotypeInput struct {
	Gene      string `json:"gene"`
	Phenotype string `json:"phenotype"`
}

// DDIAlert represents a Drug-Drug Interaction finding.
type DDIAlert struct {
	RuleID            string     `json:"rule_id"`
	RuleKind          string     `json:"rule_kind"`
	Severity          string     `json:"severity"`
	EvidenceLevel     string     `json:"evidence_level"`
	MechanismCategory string     `json:"mechanism_category"`
	Directionality    string     `json:"directionality"`
	PrecipitantDrugs  []string   `json:"precipitant_drugs,omitempty"`
	ObjectDrugs       []string   `json:"object_drugs,omitempty"`
	InvolvedDrugs     []string   `json:"involved_drugs"`
	ClinicalEffects   string     `json:"clinical_effects"`
	Management        string     `json:"management"`
	Citations         []Citation `json:"citations"`
}

// InteractionsResponse is returned by POST /v1/cds/interactions/check.
type InteractionsResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       string                 `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []DDIAlert             `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// DosingEvaluateRequest is the payload for POST /v1/cds/dosing/evaluate.
type DosingEvaluateRequest struct {
	Medications []MedicationInput `json:"medications"`
	Patient     *PatientInput     `json:"patient,omitempty"`
}

// DosingAlert represents a renal, weight, ceiling, or geriatric dosing alert.
type DosingAlert struct {
	RuleID             string     `json:"rule_id"`
	DrugName           string     `json:"drug_name"`
	SubstanceName      string     `json:"substance_name"`
	Severity           string     `json:"severity"`
	Category           string     `json:"category"`
	RenalMetricUsed    string     `json:"renal_metric_used,omitempty"`
	RenalValue         *string    `json:"renal_value,omitempty"`
	PrescribedDailyMg  *string    `json:"prescribed_daily_mg,omitempty"`
	MaxAllowedDailyMg  *string    `json:"max_allowed_daily_mg,omitempty"`
	RecommendedRangeMg string     `json:"recommended_range_mg,omitempty"`
	Guidance           string     `json:"guidance"`
	Citations          []Citation `json:"citations"`
}

// DosingEvaluateResponse is returned by POST /v1/cds/dosing/evaluate.
type DosingEvaluateResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	PatientMetrics        *PatientMetrics        `json:"patient_metrics,omitempty"`
	HighestSeverity       string                 `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []DosingAlert          `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// AllergyCheckRequest is the payload for POST /v1/cds/allergies/check.
type AllergyCheckRequest struct {
	Medications  []MedicationInput `json:"medications"`
	Allergies    []AllergyInput    `json:"allergies"`
	MinRiskLevel string            `json:"min_risk_level,omitempty"`
}

// AllergyAlert represents an exact-moiety, R1 side-chain, or SCAR-escalated allergy alert.
type AllergyAlert struct {
	RuleID       string     `json:"rule_id"`
	AllergenName string     `json:"allergen_name"`
	DrugName     string     `json:"drug_name"`
	ReactionType string     `json:"reaction_type"`
	Mechanism    string     `json:"mechanism"`
	RiskLevel    string     `json:"risk_level"`
	Severity     string     `json:"severity"`
	Rationale    string     `json:"rationale"`
	Guidance     string     `json:"guidance"`
	Citations    []Citation `json:"citations,omitempty"`
}

// AllergyCheckResponse is returned by POST /v1/cds/allergies/check.
type AllergyCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       string                 `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []AllergyAlert         `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// PGxCheckRequest is the payload for POST /v1/cds/pgx/check.
type PGxCheckRequest struct {
	Medications []MedicationInput `json:"medications"`
	Genotypes   []GenotypeInput   `json:"genotypes"`
}

// PGxAlert represents a CPIC pharmacogenomics recommendation.
type PGxAlert struct {
	RuleID         string     `json:"rule_id"`
	Gene           string     `json:"gene"`
	Phenotype      string     `json:"phenotype"`
	DrugName       string     `json:"drug_name"`
	SubstanceName  string     `json:"substance_name"`
	CPICLevel      string     `json:"cpic_level"`
	Severity       string     `json:"severity"`
	Implications   string     `json:"implications"`
	Recommendation string     `json:"recommendation"`
	Citations      []Citation `json:"citations"`
}

// PGxCheckResponse is returned by POST /v1/cds/pgx/check.
type PGxCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       string                 `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []PGxAlert             `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// DuplicationCheckRequest is the payload for POST /v1/cds/duplications/check.
type DuplicationCheckRequest struct {
	Medications []MedicationInput `json:"medications"`
}

// DuplicationAlert represents an exact-ingredient or therapeutic-class duplication finding.
type DuplicationAlert struct {
	RuleID            string     `json:"rule_id"`
	DuplicationType   string     `json:"duplication_type"`
	ClassLabel        string     `json:"class_label"`
	Severity          string     `json:"severity"`
	SharedMoiety      string     `json:"shared_moiety,omitempty"`
	InvolvedDrugs     []string   `json:"involved_drugs"`
	ClinicalRationale string     `json:"clinical_rationale"`
	Management        string     `json:"management"`
	Citations         []Citation `json:"citations"`
}

// DuplicationCheckResponse is returned by POST /v1/cds/duplications/check.
type DuplicationCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       string                 `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []DuplicationAlert     `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// RegimenReviewRequest is the payload for POST /v1/cds/regimen-review.
type RegimenReviewRequest struct {
	Medications  []MedicationInput `json:"medications"`
	Allergies    []AllergyInput    `json:"allergies,omitempty"`
	Genotypes    []GenotypeInput   `json:"genotypes,omitempty"`
	Patient      *PatientInput     `json:"patient,omitempty"`
	MinRiskLevel string            `json:"min_risk_level,omitempty"`
}

// RegimenSummary summarizes highest severity and per-engine alert counts.
type RegimenSummary struct {
	HighestSeverity       string `json:"highest_severity"`
	InteractionCount      int    `json:"interaction_count"`
	DosingAlertCount      int    `json:"dosing_alert_count"`
	AllergyAlertCount     int    `json:"allergy_alert_count"`
	PGxAlertCount         int    `json:"pgx_alert_count"`
	DuplicationAlertCount int    `json:"duplication_alert_count"`
}

// RegimenReviewResponse is returned by POST /v1/cds/regimen-review.
type RegimenReviewResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []UnmappedInput        `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	PatientMetrics        *PatientMetrics        `json:"patient_metrics,omitempty"`
	Summary               RegimenSummary         `json:"summary"`
	Interactions          []DDIAlert             `json:"interactions"`
	DosingAlerts          []DosingAlert          `json:"dosing_alerts"`
	AllergyAlerts         []AllergyAlert         `json:"allergy_alerts"`
	PGxAlerts             []PGxAlert             `json:"pgx_alerts"`
	DuplicationAlerts     []DuplicationAlert     `json:"duplication_alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// SeverityRank converts a CDS severity string into an ordered rank for threshold comparison.
func SeverityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "contraindicated":
		return 4
	case "major":
		return 3
	case "moderate":
		return 2
	case "minor":
		return 1
	default:
		return 0
	}
}
