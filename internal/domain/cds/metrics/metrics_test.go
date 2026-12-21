package metrics

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestCalculate_ObeseFemaleAdjBW(t *testing.T) {
	// Golden pharmacist scenario: 68yo female, 92 kg, 162 cm, SCr 1.6 mg/dL
	// IBW = 45.5 + 2.3*(63.7795 - 60) = 54.2 kg
	// ABW (92.0) > 1.2 * IBW (65.0) => AdjBW = 54.19 + 0.4*(92 - 54.19) = 69.3 kg
	// CrCl = ((140-68)*69.3157)/(72*1.6) * 0.85 = 36.8 mL/min
	// CKD-EPI 2021 = 34.9 mL/min/1.73m2
	got, err := Calculate(PatientInput{
		AgeYears:           68,
		Sex:                SexFemale,
		WeightKg:           decimal.RequireFromString("92.0"),
		HeightCm:           decimal.RequireFromString("162.0"),
		SerumCreatinineMgD: decimal.RequireFromString("1.6"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertDecClose(t, "IBWKg", got.IBWKg, "54.2", "0.1")
	assertDecClose(t, "AdjBWKg", got.AdjBWKg, "69.3", "0.1")
	assertDecClose(t, "BSAM2", got.BSAM2, "2.03", "0.02")
	if got.CrCl == nil || !strings.Contains(got.CrCl.Formula, "AdjBW") {
		t.Fatalf("expected AdjBW selection in CrCl formula, got %+v", got.CrCl)
	}
	assertDecClose(t, "CrCl", got.CrCl.Value, "36.8", "0.1")
	assertDecClose(t, "eGFR", got.EGFR.Value, "34.9", "0.2")
}

func TestCalculate_UnderweightMaleUsesABW(t *testing.T) {
	// 50yo male, 55 kg, 178 cm (~70 in => IBW ~73.2 kg). ABW < IBW => ABW used.
	got, err := Calculate(PatientInput{
		AgeYears:           50,
		Sex:                SexMale,
		WeightKg:           decimal.RequireFromString("55.0"),
		HeightCm:           decimal.RequireFromString("178.0"),
		SerumCreatinineMgD: decimal.RequireFromString("1.0"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.CrCl == nil || !strings.Contains(got.CrCl.Formula, "ABW used") {
		t.Fatalf("expected ABW selection for underweight male, got %+v", got.CrCl)
	}
	// ((140-50)*55)/(72*1.0) = 68.75 -> 68.8
	assertDecClose(t, "CrCl", got.CrCl.Value, "68.8", "0.1")
}

func TestCalculate_ValidationErrors(t *testing.T) {
	_, err := Calculate(PatientInput{
		AgeYears: 10,
		Sex:      SexMale,
		WeightKg: decimal.NewFromInt(30),
		HeightCm: decimal.NewFromInt(140),
	})
	if err == nil {
		t.Fatal("expected error for pediatric age in adult calculator")
	}
}

func assertDecClose(t *testing.T, label string, got decimal.Decimal, wantStr, tolStr string) {
	t.Helper()
	want := decimal.RequireFromString(wantStr)
	tol := decimal.RequireFromString(tolStr)
	diff := got.Sub(want).Abs()
	if diff.GreaterThan(tol) {
		t.Errorf("%s = %s, want %s (±%s)", label, got.String(), want.String(), tol.String())
	}
}
