package dosing

import (
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/shopspring/decimal"
)

func sampleRules() []Rule {
	return []Rule{
		{
			RuleID:        "DOSE-METFORMIN-ADULT-T2DM",
			SubstanceUNII: "9100L32L2N",
			SubstanceName: "Metformin",
			Route:         "ORAL",
			Spec: RuleSpec{
				WeightBasis:     "FIXED",
				RenalMetric:     "EGFR",
				MaxSingleDoseMg: "1000",
				MaxDailyDoseMg:  "2550",
				RenalTiers: []RenalTier{
					{MaxExclusive: "30", Action: "contraindicated", Severity: "contraindicated", Guidance: "Contraindicated at eGFR < 30."},
					{MinInclusive: "30", MaxExclusive: "45", Action: "adjust_and_caution", Severity: "major", MaxDailyDoseMg: "1000", Guidance: "Cap at 1000 mg/day."},
					{MinInclusive: "45", Action: "standard", Severity: "none", Guidance: "Standard dosing."},
				},
			},
		},
		{
			RuleID:        "DOSE-VANCOMYCIN-ADULT-IV",
			SubstanceUNII: "6Q205EH1VU",
			SubstanceName: "Vancomycin",
			Route:         "INTRAVENOUS",
			Spec: RuleSpec{
				WeightBasis:     "ABW",
				RenalMetric:     "CRCL",
				TargetMgPerKgMn: "15",
				TargetMgPerKgMx: "20",
				MaxSingleDoseMg: "2000",
				MaxDailyDoseMg:  "4000",
			},
		},
	}
}

func TestEvaluate_MetforminContraindicatedAtEGFRBelow30(t *testing.T) {
	pm := &metrics.PatientMetrics{
		EGFR: &metrics.CalculatedMetric{Value: decimal.RequireFromString("25.0"), Unit: "mL/min/1.73m2"},
	}
	orders := []MedicationOrder{
		{DisplayName: "Metformin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"9100L32L2N"}},
	}

	res := Evaluate(orders, pm, sampleRules(), nil)
	if res.HighestSeverity != ddi.SeverityContraindicated {
		t.Fatalf("HighestSeverity = %q, want contraindicated", res.HighestSeverity)
	}
	if res.TotalFound != 1 || res.Alerts[0].Category != "renal_contraindication" {
		t.Fatalf("unexpected alerts: %+v", res.Alerts)
	}
}

func TestEvaluate_MetforminExceedsRenalCapAtEGFR35(t *testing.T) {
	pm := &metrics.PatientMetrics{
		EGFR: &metrics.CalculatedMetric{Value: decimal.RequireFromString("35.0"), Unit: "mL/min/1.73m2"},
	}
	orders := []MedicationOrder{
		{
			DisplayName:    "Metformin 1000 mg",
			Route:          "ORAL",
			SubstanceUNIIs: []string{"9100L32L2N"},
			Dose:           &PrescribedDose{Value: decimal.NewFromInt(1000), UCUM: "mg", Frequency: "BID"}, // 2000 mg/day > 1000 mg renal cap
		},
	}

	res := Evaluate(orders, pm, sampleRules(), nil)
	if res.HighestSeverity != ddi.SeverityMajor {
		t.Fatalf("HighestSeverity = %q, want major", res.HighestSeverity)
	}
	if res.TotalFound != 2 {
		t.Fatalf("expected 2 alerts (renal_adjustment + max_daily_dose_exceeded), got %d: %+v", res.TotalFound, res.Alerts)
	}
}

func TestEvaluate_VancomycinMaxSingleDoseCap(t *testing.T) {
	pm := &metrics.PatientMetrics{
		ABWKg: decimal.RequireFromString("120.0"),
		CrCl:  &metrics.CalculatedMetric{Value: decimal.RequireFromString("85.0"), Unit: "mL/min"},
	}
	orders := []MedicationOrder{
		{
			DisplayName:    "Vancomycin IV",
			Route:          "INTRAVENOUS",
			SubstanceUNIIs: []string{"6Q205EH1VU"},
			Dose:           &PrescribedDose{Value: decimal.NewFromInt(2500), UCUM: "mg", Frequency: "Q12H"},
		},
	}

	res := Evaluate(orders, pm, sampleRules(), nil)
	if res.HighestSeverity != ddi.SeverityMajor {
		t.Fatalf("HighestSeverity = %q, want major", res.HighestSeverity)
	}
	foundSingle := false
	for _, a := range res.Alerts {
		if a.Category == "max_single_dose_exceeded" {
			foundSingle = true
		}
	}
	if !foundSingle {
		t.Fatalf("expected max_single_dose_exceeded alert, got %+v", res.Alerts)
	}
}
