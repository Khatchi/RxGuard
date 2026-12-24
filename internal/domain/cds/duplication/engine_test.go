package duplication

import (
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

func sampleRules() []Rule {
	return []Rule{
		{
			RuleID:            "DUP-CLASS-RAAS",
			ClassLabel:        "RAAS Inhibitors (ACE Inhibitor / ARB / Aliskiren)",
			Severity:          ddi.SeverityContraindicated,
			MaxAllowed:        1,
			MatchSpec:         MatchSpec{ATCPrefixes: []string{"C09A", "C09C"}, INNList: []string{"lisinopril", "losartan", "enalapril"}},
			ClinicalRationale: "Dual RAAS blockade increases hyperkalemia, hypotension, and AKI without mortality benefit.",
			Management:        "Discontinue one RAAS agent.",
			Citations:         []ddi.Citation{{Source: "NEJM", Title: "ONTARGET Trial", PMID: "18378520"}},
		},
		{
			RuleID:            "DUP-CLASS-NSAID-SYSTEMIC",
			ClassLabel:        "Systemic NSAIDs",
			Severity:          ddi.SeverityMajor,
			MaxAllowed:        1,
			MatchSpec:         MatchSpec{ATCPrefixes: []string{"M01A"}, INNList: []string{"ibuprofen", "naproxen", "diclofenac"}, ExcludeRoutes: []string{"TOPICAL", "OPHTHALMIC"}},
			ClinicalRationale: "Concurrent systemic NSAIDs compound GI hemorrhage and acute kidney injury risk.",
			Management:        "Consolidate to a single systemic NSAID at the lowest effective dose.",
		},
	}
}

// TestEvaluate_ExactCombinationIngredientDuplication verifies Augmentin + Amoxicillin overlap.
func TestEvaluate_ExactCombinationIngredientDuplication(t *testing.T) {
	meds := []MedicationContext{
		{
			DisplayName: "Amoxicillin 875 mg / Clavulanate 125 mg Oral Tablet",
			Route:       "ORAL",
			Ingredients: []IngredientRef{
				{UNII: "804826J2HU", INN: "amoxicillin", Name: "Amoxicillin"},
				{UNII: "23521W1S24", INN: "clavulanic acid", Name: "Clavulanic Acid"},
			},
		},
		{
			DisplayName: "Amoxicillin 500 mg Oral Capsule",
			Route:       "ORAL",
			Ingredients: []IngredientRef{
				{UNII: "804826J2HU", INN: "amoxicillin", Name: "Amoxicillin"},
			},
		},
	}

	res := Evaluate(meds, sampleRules(), nil)
	if res.HighestSeverity != ddi.SeverityMajor || res.TotalFound != 1 {
		t.Fatalf("expected 1 major exact duplication alert, got %+v", res)
	}
	if res.Alerts[0].DuplicationType != TypeExactIngredient || res.Alerts[0].SharedMoiety != "Amoxicillin" {
		t.Fatalf("unexpected alert: %+v", res.Alerts[0])
	}
}

// TestEvaluate_RouteAwareExactAndClassDuplication verifies systemic vs. localized nuance.
func TestEvaluate_RouteAwareExactAndClassDuplication(t *testing.T) {
	// Oral Ibuprofen + Topical Diclofenac: route-excluded from systemic NSAID class duplication.
	resExcluded := Evaluate([]MedicationContext{
		{DisplayName: "Ibuprofen 400 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Diclofenac 1% Topical Gel", Route: "TOPICAL", Ingredients: []IngredientRef{{INN: "diclofenac", Name: "Diclofenac"}}, ATCCodes: []string{"M01AB05"}},
	}, sampleRules(), nil)
	if resExcluded.TotalFound != 0 || resExcluded.HighestSeverity != ddi.SeverityNone {
		t.Fatalf("expected topical diclofenac excluded from systemic NSAID class duplication, got %+v", resExcluded)
	}

	// Oral Diclofenac + Topical Diclofenac: exact ingredient overlap downgraded to moderate.
	resMixedRoute := Evaluate([]MedicationContext{
		{DisplayName: "Diclofenac 50 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "diclofenac", Name: "Diclofenac"}}},
		{DisplayName: "Diclofenac 1% Topical Gel", Route: "TOPICAL", Ingredients: []IngredientRef{{INN: "diclofenac", Name: "Diclofenac"}}},
	}, sampleRules(), nil)
	if resMixedRoute.TotalFound != 1 || resMixedRoute.HighestSeverity != ddi.SeverityModerate {
		t.Fatalf("expected moderate exact duplication for oral+topical diclofenac, got %+v", resMixedRoute)
	}
}

// TestEvaluate_DualRAASContraindicated verifies INN-only bulk drug matching on therapeutic class rules.
func TestEvaluate_DualRAASContraindicated(t *testing.T) {
	res := Evaluate([]MedicationContext{
		{DisplayName: "Lisinopril 10 mg Oral Tablet", Route: "ORAL", SubstanceINNs: []string{"lisinopril"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "Losartan Potassium 50 mg Oral Tablet", Route: "ORAL", SubstanceINNs: []string{"losartan"}},
	}, sampleRules(), nil)
	if res.TotalFound != 1 || res.HighestSeverity != ddi.SeverityContraindicated {
		t.Fatalf("expected contraindicated dual RAAS alert, got %+v", res)
	}
	if res.Alerts[0].RuleID != "DUP-CLASS-RAAS" || res.Alerts[0].DuplicationType != TypeTherapeuticClass {
		t.Fatalf("unexpected alert: %+v", res.Alerts[0])
	}
}

// TestEvaluate_NoRedundantClassSpamWhenExactCoversPair verifies alert-fatigue suppression.
func TestEvaluate_NoRedundantClassSpamWhenExactCoversPair(t *testing.T) {
	// Two oral Ibuprofen products -> exact alert ONLY (no duplicate NSAID class alert for the same pair).
	resSamePair := Evaluate([]MedicationContext{
		{DisplayName: "Ibuprofen 200 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Ibuprofen 600 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
	}, sampleRules(), nil)
	if resSamePair.TotalFound != 1 || resSamePair.Alerts[0].DuplicationType != TypeExactIngredient {
		t.Fatalf("expected 1 exact alert without redundant class spam, got %+v", resSamePair)
	}

	// Adding Naproxen -> class alert ALSO fires because a distinct NSAID moiety is present.
	resWithThird := Evaluate([]MedicationContext{
		{DisplayName: "Ibuprofen 200 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Ibuprofen 600 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Naproxen 500 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "naproxen", Name: "Naproxen"}}},
	}, sampleRules(), nil)
	if resWithThird.TotalFound != 2 {
		t.Fatalf("expected both exact + class alerts when 3rd distinct NSAID is added, got %+v", resWithThird)
	}
}

// TestEvaluate_CleanRegimenAndUnmapped verifies severity="none" and non-silent unmapped propagation.
func TestEvaluate_CleanRegimenAndUnmapped(t *testing.T) {
	unmapped := []ddi.UnmappedInput{{Field: "medications[1]", System: "NDC", Code: "99999-999-99", Reason: "code_not_found"}}
	res := Evaluate([]MedicationContext{
		{DisplayName: "Metformin 500 mg Oral Tablet", Route: "ORAL", Ingredients: []IngredientRef{{INN: "metformin", Name: "Metformin"}}},
	}, sampleRules(), unmapped)
	if res.HighestSeverity != ddi.SeverityNone || res.TotalFound != 0 || !res.IncompleteEvaluation || len(res.UnmappedInputs) != 1 {
		t.Fatalf("unexpected clean/unmapped result: %+v", res)
	}
}
