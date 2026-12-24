package regimen

import (
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/duplication"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
	"github.com/shopspring/decimal"
)

func TestReview_UnifiedGeriatricRegimen(t *testing.T) {
	// 68yo obese female (SCr 1.6 -> eGFR ~34.9, AdjBW CrCl ~36.8) with Amoxicillin IgE allergy
	// receiving Clarithromycin + Simvastatin + Metformin 1000 mg BID + Cefazolin + 1 unmapped NDC.
	res, err := Review(Input{
		Patient: &metrics.PatientInput{
			AgeYears:           68,
			Sex:                metrics.SexFemale,
			WeightKg:           decimal.RequireFromString("92.0"),
			HeightCm:           decimal.RequireFromString("162.0"),
			SerumCreatinineMgD: decimal.RequireFromString("1.6"),
		},
		DDIMeds: []ddi.MedicationContext{
			{DisplayName: "Clarithromycin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}},
			{DisplayName: "Simvastatin 40 mg", Route: "ORAL", SubstanceUNIIs: []string{"AGG2FN16EV"}},
		},
		DosingOrders: []dosing.MedicationOrder{
			{
				DisplayName:    "Metformin 1000 mg",
				Route:          "ORAL",
				SubstanceUNIIs: []string{"9100L32L2N"},
				Dose:           &dosing.PrescribedDose{Value: decimal.NewFromInt(1000), UCUM: "mg", Frequency: "BID"},
			},
		},
		AllergyMeds: []allergy.MedicationContext{
			{DisplayName: "Cefazolin 1000 mg IV", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}},
		},
		PGxMeds: []pgx.MedicationContext{
			{DisplayName: "Clopidogrel 75 mg", SubstanceUNIIs: []string{"A74586SNO7"}},
		},
		DuplicationMeds: []duplication.MedicationContext{
			{DisplayName: "Lisinopril 10 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{INN: "lisinopril", Name: "Lisinopril"}}, ATCCodes: []string{"C09AA03"}},
			{DisplayName: "Losartan 50 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{INN: "losartan", Name: "Losartan"}}},
		},
		Allergies: []allergy.AllergyContext{
			{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionIgEAnaphylaxis},
		},
		Genotypes: []pgx.GenotypeInput{
			{Gene: "CYP2C19", Phenotype: "PM"},
		},
		DDIRules: []ddi.Rule{
			{
				RuleID: "DDI-CYP3A4-CLARITHROMYCIN-SIMVASTATIN", RuleKind: "pair", Severity: ddi.SeverityContraindicated,
				MatchSpec: ddi.MatchSpec{
					Precipitant: &ddi.Selector{Type: "substance_unii", Values: []string{"H1250JIK0A"}},
					Object:      &ddi.Selector{Type: "substance_unii", Values: []string{"AGG2FN16EV"}},
				},
			},
		},
		DosingRules: []dosing.Rule{
			{
				RuleID: "DOSE-METFORMIN-ADULT-T2DM", SubstanceUNII: "9100L32L2N", SubstanceName: "Metformin", Route: "ORAL",
				Spec: dosing.RuleSpec{
					RenalMetric: "EGFR",
					RenalTiers:  []dosing.RenalTier{{MinInclusive: "30", MaxExclusive: "45", Action: "adjust_and_caution", Severity: "major", MaxDailyDoseMg: "1000"}},
				},
			},
		},
		AllergyRules: []allergy.CrossReactivityRule{
			{RuleID: "ALLERGY-BLACTAM-R1-AMOX-CEFAZOLIN", AllergenGroupCode: "R1_AMINO_PENICILLIN", TargetGroupCode: "R1_CEFAZOLIN_UNIQUE", Mechanism: "R1_SIDE_CHAIN", RiskLevel: allergy.RiskNegligible},
		},
		PGxRules: []pgx.Rule{
			{RuleID: "PGX-CYP2C19-CLOPIDOGREL-PM", Gene: "CYP2C19", Phenotype: "Poor Metabolizer", SubstanceUNII: "A74586SNO7", SubstanceName: "Clopidogrel", CPICLevel: "A", Recommendation: "Avoid clopidogrel; use prasugrel or ticagrelor."},
		},
		DuplicationRules: []duplication.Rule{
			{RuleID: "DUP-CLASS-RAAS", ClassLabel: "RAAS Inhibitors", Severity: ddi.SeverityContraindicated, MaxAllowed: 1, MatchSpec: duplication.MatchSpec{ATCPrefixes: []string{"C09A"}, INNList: []string{"losartan"}}},
		},
		Unmapped: []ddi.UnmappedInput{{Field: "medications[4]", System: "NDC", Code: "99999-999-99", Reason: "code_not_found"}},
	})
	if err != nil {
		t.Fatalf("Review error: %v", err)
	}
	if !res.IncompleteEvaluation || len(res.UnmappedInputs) != 1 {
		t.Fatalf("expected incomplete_evaluation=true, got %+v", res)
	}
	if res.Summary.HighestSeverity != ddi.SeverityContraindicated {
		t.Fatalf("HighestSeverity = %q, want contraindicated", res.Summary.HighestSeverity)
	}
	if res.Summary.InteractionCount != 1 || res.Summary.DosingAlertCount != 2 || res.Summary.AllergyAlertCnt != 1 || res.Summary.PGxAlertCount != 1 || res.Summary.DuplicationAlertCount != 1 {
		t.Fatalf("unexpected summary counts: %+v", res.Summary)
	}
	if res.AllergyAlerts[0].Severity != allergy.SeverityInfo || res.AllergyAlerts[0].RiskLevel != allergy.RiskNegligible {
		t.Fatalf("expected Cefazolin info/negligible reassurance, got %+v", res.AllergyAlerts[0])
	}
}

func TestReview_NegligibleAllergyOnly_KeepsHighestSeverityNone(t *testing.T) {
	res, err := Review(Input{
		AllergyMeds: []allergy.MedicationContext{
			{DisplayName: "Cefazolin 1000 mg IV", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}},
		},
		Allergies: []allergy.AllergyContext{
			{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionIgEAnaphylaxis},
		},
		AllergyRules: []allergy.CrossReactivityRule{
			{RuleID: "ALLERGY-BLACTAM-R1-AMOX-CEFAZOLIN", AllergenGroupCode: "R1_AMINO_PENICILLIN", TargetGroupCode: "R1_CEFAZOLIN_UNIQUE", Mechanism: "R1_SIDE_CHAIN", RiskLevel: allergy.RiskNegligible},
		},
	})
	if err != nil {
		t.Fatalf("Review error: %v", err)
	}
	if res.Summary.AllergyAlertCnt != 1 || res.Summary.HighestSeverity != ddi.SeverityNone {
		t.Fatalf("expected 1 negligible alert with highest_severity=none, got %+v", res.Summary)
	}
}
