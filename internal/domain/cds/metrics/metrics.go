package metrics

import (
	"fmt"
	"math"
	"strings"

	"github.com/shopspring/decimal"
)

type Sex string

const (
	SexMale   Sex = "male"
	SexFemale Sex = "female"
)

type PatientInput struct {
	AgeYears           int             `json:"age_years"`
	Sex                Sex             `json:"sex"`
	WeightKg           decimal.Decimal `json:"weight_kg"`
	HeightCm           decimal.Decimal `json:"height_cm"`
	SerumCreatinineMgD decimal.Decimal `json:"serum_creatinine_mg_dl"`
}

type CalculatedMetric struct {
	Value   decimal.Decimal `json:"value"`
	Unit    string          `json:"unit"`
	Formula string          `json:"formula"`
}

type PatientMetrics struct {
	ABWKg     decimal.Decimal   `json:"abw_kg"`
	IBWKg     decimal.Decimal   `json:"ibw_kg"`
	AdjBWKg   decimal.Decimal   `json:"adjbw_kg"`
	BSAM2     decimal.Decimal   `json:"bsa_m2"`
	CrCl      *CalculatedMetric `json:"crcl_ml_min,omitempty"`
	EGFR      *CalculatedMetric `json:"egfr_ml_min_1_73m2,omitempty"`
	Warnings  []string          `json:"warnings,omitempty"`
}

var (
	decCmPerInch    = decimal.RequireFromString("2.54")
	decSixty        = decimal.NewFromInt(60)
	decDevineSlope  = decimal.RequireFromString("2.3")
	decMaleBase     = decimal.NewFromInt(50)
	decFemaleBase   = decimal.RequireFromString("45.5")
	decAdjFactor    = decimal.RequireFromString("0.4")
	decObeseRatio   = decimal.RequireFromString("1.2")
	dec140          = decimal.NewFromInt(140)
	dec72           = decimal.NewFromInt(72)
	decFemaleCrCl   = decimal.RequireFromString("0.85")
	decMinHeightCm  = decimal.RequireFromString("152.4")
)

// Calculate computes anthropometric and renal function metrics using exact decimal arithmetic
// where algebraically closed and transparent rounding (1 decimal place for kg/CrCl/eGFR, 2 for BSA).
func Calculate(in PatientInput) (*PatientMetrics, error) {
	sex := Sex(strings.ToLower(strings.TrimSpace(string(in.Sex))))
	if sex != SexMale && sex != SexFemale {
		return nil, fmt.Errorf("sex must be 'male' or 'female'")
	}
	if in.AgeYears < 18 || in.AgeYears > 120 {
		return nil, fmt.Errorf("adult clinical calculators require age_years between 18 and 120")
	}
	if !in.WeightKg.IsPositive() {
		return nil, fmt.Errorf("weight_kg must be greater than 0")
	}
	if !in.HeightCm.IsPositive() {
		return nil, fmt.Errorf("height_cm must be greater than 0")
	}

	var warnings []string
	if in.HeightCm.LessThan(decMinHeightCm) {
		warnings = append(warnings, "Height < 152.4 cm (5 ft): Devine IBW equation is less validated below 5 feet.")
	}

	heightIn := in.HeightCm.Div(decCmPerInch)
	base := decMaleBase
	if sex == SexFemale {
		base = decFemaleBase
	}
	ibw := base.Add(decDevineSlope.Mul(heightIn.Sub(decSixty)))
	if ibw.LessThanOrEqual(decimal.Zero) {
		return nil, fmt.Errorf("computed IBW is non-positive for height_cm=%s", in.HeightCm.String())
	}

	adjBW := ibw.Add(decAdjFactor.Mul(in.WeightKg.Sub(ibw)))

	// Mosteller BSA = sqrt((height_cm * weight_kg) / 3600)
	hFloat, _ := in.HeightCm.Float64()
	wFloat, _ := in.WeightKg.Float64()
	bsa := decimal.NewFromFloat(math.Sqrt((hFloat * wFloat) / 3600.0)).Round(2)

	res := &PatientMetrics{
		ABWKg:    in.WeightKg.Round(1),
		IBWKg:    ibw.Round(1),
		AdjBWKg:  adjBW.Round(1),
		BSAM2:    bsa,
		Warnings: warnings,
	}

	if in.SerumCreatinineMgD.IsPositive() {
		// Cockcroft-Gault weight selection:
		// Underweight (ABW < IBW) -> ABW; Obese (ABW > 120% IBW) -> AdjBW; Otherwise -> IBW.
		dosingWeight := ibw
		weightBasis := "IBW used (ABW within 100-120% IBW)"
		if in.WeightKg.LessThan(ibw) {
			dosingWeight = in.WeightKg
			weightBasis = "ABW used (ABW < IBW)"
		} else if in.WeightKg.GreaterThan(ibw.Mul(decObeseRatio)) {
			dosingWeight = adjBW
			weightBasis = "AdjBW used (ABW > 120% IBW)"
		}

		ageFactor := dec140.Sub(decimal.NewFromInt(int64(in.AgeYears)))
		crcl := ageFactor.Mul(dosingWeight).Div(dec72.Mul(in.SerumCreatinineMgD))
		if sex == SexFemale {
			crcl = crcl.Mul(decFemaleCrCl)
		}
		res.CrCl = &CalculatedMetric{
			Value:   crcl.Round(1),
			Unit:    "mL/min",
			Formula: fmt.Sprintf("Cockcroft-Gault (%s)", weightBasis),
		}

		// CKD-EPI 2021 (Race-Free)
		scrFloat, _ := in.SerumCreatinineMgD.Float64()
		kappa := 0.9
		alpha := -0.302
		sexMult := 1.0
		if sex == SexFemale {
			kappa = 0.7
			alpha = -0.241
			sexMult = 1.012
		}
		ratio := scrFloat / kappa
		egfrFloat := 142.0 *
			math.Pow(math.Min(ratio, 1.0), alpha) *
			math.Pow(math.Max(ratio, 1.0), -1.200) *
			math.Pow(0.9938, float64(in.AgeYears)) *
			sexMult

		res.EGFR = &CalculatedMetric{
			Value:   decimal.NewFromFloat(egfrFloat).Round(1),
			Unit:    "mL/min/1.73m2",
			Formula: "CKD-EPI 2021 (Race-Free)",
		}
	}

	return res, nil
}
