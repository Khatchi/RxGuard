package ddi

import "testing"

func testRules() []Rule {
	return []Rule{
		{
			RuleID:            "DDI-CYP3A4-CLARITHROMYCIN-SIMVASTATIN",
			RuleKind:          "pair",
			Severity:          SeverityContraindicated,
			EvidenceLevel:     "established",
			MechanismCategory: "PK_CYP3A4_INHIBITION",
			Directionality:    "directed",
			MatchSpec: MatchSpec{
				Precipitant: &Selector{Type: "substance_unii", Values: []string{"H1250JIK0A"}, Routes: []string{"ORAL", "INTRAVENOUS"}},
				Object:      &Selector{Type: "substance_unii", Values: []string{"AGG2FN16EV"}, Routes: []string{"ORAL"}},
			},
			ClinicalEffects: "Severe rhabdomyolysis risk.",
			Management:      "Contraindicated.",
		},
		{
			RuleID:            "DDI-MULTI-TRIPLE-WHAMMY",
			RuleKind:          "multi_drug",
			Severity:          SeverityMajor,
			EvidenceLevel:     "established",
			MechanismCategory: "PD_NEPHROTOXICITY_TRIPLE_WHAMMY",
			Directionality:    "group",
			MatchSpec: MatchSpec{
				RequiredGroups: []Selector{
					{Label: "Systemic NSAID", Type: "class_atc_prefix", Values: []string{"M01A"}, ExcludeRoutes: []string{"TOPICAL", "OPHTHALMIC"}},
					{Label: "ACEi/ARB", Type: "class_atc_prefix", Values: []string{"C09A", "C09C"}},
					{Label: "Diuretic", Type: "class_atc_prefix", Values: []string{"C03"}},
				},
			},
			ClinicalEffects: "High risk of AKI.",
			Management:      "Avoid systemic NSAID.",
		},
	}
}

func TestEvaluate_ClarithromycinSimvastatin_DirectedContraindicated(t *testing.T) {
	meds := []MedicationContext{
		{DisplayName: "Clarithromycin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
		{DisplayName: "Simvastatin 40 mg", Route: "ORAL", SubstanceUNIIs: []string{"AGG2FN16EV"}, ATCCodes: []string{"C10AA01"}},
	}
	res := Evaluate(meds, testRules(), nil)
	if res.HighestSeverity != SeverityContraindicated {
		t.Fatalf("HighestSeverity = %q, want contraindicated", res.HighestSeverity)
	}
	if res.TotalFound != 1 {
		t.Fatalf("TotalFound = %d, want 1", res.TotalFound)
	}
	a := res.Alerts[0]
	if len(a.PrecipitantDrugs) != 1 || a.PrecipitantDrugs[0] != "Clarithromycin 500 mg" {
		t.Fatalf("unexpected precipitant: %v", a.PrecipitantDrugs)
	}
	if len(a.ObjectDrugs) != 1 || a.ObjectDrugs[0] != "Simvastatin 40 mg" {
		t.Fatalf("unexpected object: %v", a.ObjectDrugs)
	}
}

func TestEvaluate_TripleWhammy_OralTriggers_TopicalDoesNot(t *testing.T) {
	baseMeds := []MedicationContext{
		{DisplayName: "Lisinopril 10 mg", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "Hydrochlorothiazide 25 mg", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
	}

	// Oral Ibuprofen MUST trigger Triple Whammy
	oralRegimen := append(append([]MedicationContext{}, baseMeds...), MedicationContext{
		DisplayName: "Ibuprofen 400 mg", Route: "ORAL", SubstanceUNIIs: []string{"WK2XYI10QM"}, ATCCodes: []string{"M01AE01"},
	})
	oralRes := Evaluate(oralRegimen, testRules(), nil)
	if oralRes.TotalFound != 1 || oralRes.Alerts[0].RuleID != "DDI-MULTI-TRIPLE-WHAMMY" {
		t.Fatalf("expected Triple Whammy for oral ibuprofen, got %+v", oralRes)
	}

	// Topical Diclofenac MUST NOT trigger Triple Whammy
	topicalRegimen := append(append([]MedicationContext{}, baseMeds...), MedicationContext{
		DisplayName: "Diclofenac 1% Topical Gel", Route: "TOPICAL", SubstanceUNIIs: []string{"144O8QL0L1"}, ATCCodes: []string{"M01AB05"},
	})
	topicalRes := Evaluate(topicalRegimen, testRules(), nil)
	if topicalRes.TotalFound != 0 || topicalRes.HighestSeverity != SeverityNone {
		t.Fatalf("expected NO interaction for topical diclofenac, got %+v", topicalRes)
	}
}

func TestEvaluate_CleanRegimen_ReturnsNone_AndUnmappedFlagsIncomplete(t *testing.T) {
	meds := []MedicationContext{
		{DisplayName: "Metformin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"9100L32L2N"}, ATCCodes: []string{"A10BA02"}},
		{DisplayName: "Amlodipine 5 mg", Route: "ORAL", SubstanceUNIIs: []string{"1J444QC288"}, ATCCodes: []string{"C08CA01"}},
	}
	unmapped := []UnmappedInput{
		{Field: "medications[2]", System: "NDC", Code: "99999-999-99", Reason: "code_not_found"},
	}

	res := Evaluate(meds, testRules(), unmapped)
	if res.HighestSeverity != SeverityNone {
		t.Fatalf("clean regimen HighestSeverity = %q, want none", res.HighestSeverity)
	}
	if !res.IncompleteEvaluation || len(res.UnmappedInputs) != 1 {
		t.Fatalf("expected incomplete_evaluation=true with 1 unmapped input, got %+v", res)
	}
}
