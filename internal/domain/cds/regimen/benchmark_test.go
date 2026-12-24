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

func BenchmarkReview_FullGeriatricRegimen(b *testing.B) {
	in := Input{
		Patient: &metrics.PatientInput{
			AgeYears:           68,
			Sex:                metrics.SexFemale,
			WeightKg:           decimal.RequireFromString("92.0"),
			HeightCm:           decimal.RequireFromString("162.0"),
			SerumCreatinineMgD: decimal.RequireFromString("1.6"),
		},
		DDIMeds: []ddi.MedicationContext{
			{DisplayName: "Clarithromycin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
			{DisplayName: "Simvastatin 40 mg", Route: "ORAL", SubstanceUNIIs: []string{"AGG2FN16EV"}, ATCCodes: []string{"C10AA01"}},
			{DisplayName: "Lisinopril 10 mg", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
			{DisplayName: "Hydrochlorothiazide 25 mg", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
			{DisplayName: "Ibuprofen 400 mg", Route: "ORAL", SubstanceUNIIs: []string{"WK2XYI10QM"}, ATCCodes: []string{"M01AE01"}},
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
			{DisplayName: "Cephalexin 500 mg", SubstanceUNIIs: []string{"OBN7UDS42Y"}, R1Groups: []string{"R1_AMINO_CEPHALOSPORIN_1G"}},
			{DisplayName: "Cefazolin 1000 mg IV", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}},
		},
		PGxMeds: []pgx.MedicationContext{
			{DisplayName: "Clopidogrel 75 mg", SubstanceUNIIs: []string{"A74586SNO7"}},
		},
		DuplicationMeds: []duplication.MedicationContext{
			{DisplayName: "Lisinopril 10 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "E7199S1YWR", INN: "lisinopril", Name: "Lisinopril"}}, ATCCodes: []string{"C09AA03"}},
			{DisplayName: "Ibuprofen 400 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "WK2XYI10QM", INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
			{DisplayName: "Naproxen 500 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{INN: "naproxen", Name: "Naproxen"}}},
		},
		Allergies: []allergy.AllergyContext{
			{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionIgEAnaphylaxis},
		},
		Genotypes: []pgx.GenotypeInput{{Gene: "CYP2C19", Phenotype: "PM"}},
		DDIRules: []ddi.Rule{
			{
				RuleID: "DDI-CYP3A4-CLARITHROMYCIN-SIMVASTATIN", RuleKind: "pair", Severity: ddi.SeverityContraindicated,
				MatchSpec: ddi.MatchSpec{
					Precipitant: &ddi.Selector{Type: "substance_unii", Values: []string{"H1250JIK0A"}},
					Object:      &ddi.Selector{Type: "substance_unii", Values: []string{"AGG2FN16EV"}},
				},
			},
			{
				RuleID: "DDI-MULTI-TRIPLE-WHAMMY", RuleKind: "multi_drug", Severity: ddi.SeverityMajor,
				MatchSpec: ddi.MatchSpec{
					RequiredGroups: []ddi.Selector{
						{Type: "class_atc_prefix", Values: []string{"M01A"}, ExcludeRoutes: []string{"TOPICAL"}},
						{Type: "class_atc_prefix", Values: []string{"C09A"}},
						{Type: "class_atc_prefix", Values: []string{"C03"}},
					},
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
			{RuleID: "ALLERGY-AMOX-CEPHALEXIN", AllergenGroupCode: "R1_AMINO_PENICILLIN", TargetGroupCode: "R1_AMINO_CEPHALOSPORIN_1G", Mechanism: "R1_SIDE_CHAIN", RiskLevel: allergy.RiskHigh},
			{RuleID: "ALLERGY-AMOX-CEFAZOLIN", AllergenGroupCode: "R1_AMINO_PENICILLIN", TargetGroupCode: "R1_CEFAZOLIN_UNIQUE", Mechanism: "R1_SIDE_CHAIN", RiskLevel: allergy.RiskNegligible},
		},
		PGxRules: []pgx.Rule{
			{RuleID: "PGX-CYP2C19-CLOPIDOGREL-PM", Gene: "CYP2C19", Phenotype: "Poor Metabolizer", SubstanceUNII: "A74586SNO7", SubstanceName: "Clopidogrel", CPICLevel: "A", Recommendation: "Avoid clopidogrel; use prasugrel or ticagrelor."},
		},
		DuplicationRules: []duplication.Rule{
			{RuleID: "DUP-CLASS-NSAID-SYSTEMIC", ClassLabel: "Systemic NSAIDs", Severity: ddi.SeverityMajor, MaxAllowed: 1, MatchSpec: duplication.MatchSpec{ATCPrefixes: []string{"M01A"}, INNList: []string{"ibuprofen", "naproxen"}, ExcludeRoutes: []string{"TOPICAL"}}},
		},
	}

	b.ResetTimer()
	for b.Loop() {
		res, err := Review(in)
		if err != nil || res.Summary.HighestSeverity != ddi.SeverityContraindicated {
			b.Fatalf("unexpected result: err=%v res=%+v", err, res)
		}
	}
}
