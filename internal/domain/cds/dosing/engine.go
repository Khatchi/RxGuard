package dosing

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/shopspring/decimal"
)

type PrescribedDose struct {
	Value     decimal.Decimal `json:"value"`
	UCUM      string          `json:"ucum"`      // currently supports "mg" and "g"
	Frequency string          `json:"frequency"` // QD, BID, TID, QID, Q6H, Q8H, Q12H, Q24H, ONCE
}

type MedicationOrder struct {
	InputCode      string          `json:"input_code"`
	DisplayName    string          `json:"display_name"`
	Route          string          `json:"route"`
	SubstanceUNIIs []string        `json:"substance_uniis"`
	Dose           *PrescribedDose `json:"dose,omitempty"`
}

type RenalTier struct {
	MinInclusive   string `json:"min_inclusive,omitempty"`
	MaxExclusive   string `json:"max_exclusive,omitempty"`
	Action         string `json:"action"`   // contraindicated | adjust_and_caution | standard
	Severity       string `json:"severity"` // contraindicated | major | moderate | minor | none
	MaxDailyDoseMg string `json:"max_daily_dose_mg,omitempty"`
	Guidance       string `json:"guidance"`
}

type RuleSpec struct {
	WeightBasis     string      `json:"weight_basis"` // FIXED | ABW | IBW | AdjBW
	RenalMetric     string      `json:"renal_metric"` // EGFR | CRCL
	TargetMgPerKgMn string      `json:"target_mg_per_kg_min,omitempty"`
	TargetMgPerKgMx string      `json:"target_mg_per_kg_max,omitempty"`
	MaxSingleDoseMg string      `json:"max_single_dose_mg,omitempty"`
	MaxDailyDoseMg  string      `json:"max_daily_dose_mg,omitempty"`
	RenalTiers      []RenalTier `json:"renal_tiers,omitempty"`
}

type Rule struct {
	RuleID          string         `json:"rule_id"`
	SubstanceUNII   string         `json:"substance_unii"`
	SubstanceName   string         `json:"substance_name"`
	Population      string         `json:"population"`
	IndicationCode  string         `json:"indication_code,omitempty"`
	IndicationLabel string         `json:"indication_label"`
	Route           string         `json:"route"`
	Spec            RuleSpec       `json:"rule_spec"`
	Citations       []ddi.Citation `json:"citations"`
}

type Alert struct {
	RuleID              string           `json:"rule_id"`
	DrugName            string           `json:"drug_name"`
	SubstanceName       string           `json:"substance_name"`
	Severity            ddi.Severity     `json:"severity"`
	Category            string           `json:"category"` // renal_contraindication | renal_adjustment | max_daily_dose_exceeded | max_single_dose_exceeded | weight_based_guidance
	RenalMetricUsed     string           `json:"renal_metric_used,omitempty"`
	RenalValue          *decimal.Decimal `json:"renal_value,omitempty"`
	PrescribedDailyMg   *decimal.Decimal `json:"prescribed_daily_mg,omitempty"`
	MaxAllowedDailyMg   *decimal.Decimal `json:"max_allowed_daily_mg,omitempty"`
	RecommendedRangeMg  string           `json:"recommended_range_mg,omitempty"`
	Guidance            string           `json:"guidance"`
	Citations           []ddi.Citation   `json:"citations"`
}

type EvaluationResult struct {
	IncompleteEvaluation bool                `json:"incomplete_evaluation"`
	UnmappedInputs       []ddi.UnmappedInput `json:"unmapped_inputs"`
	HighestSeverity      ddi.Severity        `json:"highest_severity"`
	TotalFound           int                 `json:"total_found"`
	Alerts               []Alert             `json:"alerts"`
}

func ParseRuleSpec(specJSON, citJSON []byte) (RuleSpec, []ddi.Citation, error) {
	var spec RuleSpec
	if err := json.Unmarshal(specJSON, &spec); err != nil {
		return RuleSpec{}, nil, err
	}
	var cits []ddi.Citation
	if len(citJSON) > 0 {
		if err := json.Unmarshal(citJSON, &cits); err != nil {
			return RuleSpec{}, nil, err
		}
	}
	return spec, cits, nil
}

// Evaluate checks renal tiers, weight-based target ranges, and single/daily ceiling guardrails.
func Evaluate(orders []MedicationOrder, pm *metrics.PatientMetrics, rules []Rule, unmapped []ddi.UnmappedInput) EvaluationResult {
	if unmapped == nil {
		unmapped = []ddi.UnmappedInput{}
	}
	alerts := []Alert{}

	for _, order := range orders {
		for _, rule := range rules {
			if !matchesOrder(order, rule) {
				continue
			}
			alerts = append(alerts, evaluateOrderAgainstRule(order, pm, rule)...)
		}
	}

	slices.SortFunc(alerts, func(a, b Alert) int {
		return cmp.Or(
			cmp.Compare(ddi.SeverityRank(b.Severity), ddi.SeverityRank(a.Severity)),
			cmp.Compare(a.RuleID, b.RuleID),
			cmp.Compare(a.Category, b.Category),
		)
	})

	highest := ddi.SeverityNone
	if len(alerts) > 0 {
		highest = alerts[0].Severity
	}

	return EvaluationResult{
		IncompleteEvaluation: len(unmapped) > 0,
		UnmappedInputs:       unmapped,
		HighestSeverity:      highest,
		TotalFound:           len(alerts),
		Alerts:               alerts,
	}
}

func matchesOrder(order MedicationOrder, rule Rule) bool {
	if rule.Route != "" && !strings.EqualFold(order.Route, rule.Route) {
		return false
	}
	for _, u := range order.SubstanceUNIIs {
		if strings.EqualFold(u, rule.SubstanceUNII) {
			return true
		}
	}
	return false
}

func evaluateOrderAgainstRule(order MedicationOrder, pm *metrics.PatientMetrics, rule Rule) []Alert {
	var out []Alert

	effectiveMaxDailyMg := parseOptDec(rule.Spec.MaxDailyDoseMg)
	maxSingleMg := parseOptDec(rule.Spec.MaxSingleDoseMg)

	// 1. Renal tier evaluation (selects eGFR vs CrCl per rule specification).
	if pm != nil && len(rule.Spec.RenalTiers) > 0 {
		metricName, metricVal := selectRenalMetric(pm, rule.Spec.RenalMetric)
		if metricVal != nil {
			for _, tier := range rule.Spec.RenalTiers {
				if !inRenalTier(*metricVal, tier) {
					continue
				}
				if tierMax := parseOptDec(tier.MaxDailyDoseMg); tierMax != nil {
					if effectiveMaxDailyMg == nil || tierMax.LessThan(*effectiveMaxDailyMg) {
						effectiveMaxDailyMg = tierMax
					}
				}
				sev := ddi.Severity(strings.ToLower(tier.Severity))
				if ddi.SeverityRank(sev) > 0 {
					cat := "renal_adjustment"
					if tier.Action == "contraindicated" {
						cat = "renal_contraindication"
					}
					v := *metricVal
					out = append(out, Alert{
						RuleID:            rule.RuleID,
						DrugName:          order.DisplayName,
						SubstanceName:     rule.SubstanceName,
						Severity:          sev,
						Category:          cat,
						RenalMetricUsed:   metricName,
						RenalValue:        &v,
						MaxAllowedDailyMg: effectiveMaxDailyMg,
						Guidance:          tier.Guidance,
						Citations:         rule.Citations,
					})
				}
				break
			}
		}
	}

	// 2. Weight-based dosing calculation (e.g., Vancomycin 15-20 mg/kg ABW capped at max_single_dose_mg).
	if pm != nil && rule.Spec.TargetMgPerKgMn != "" && rule.Spec.TargetMgPerKgMx != "" {
		w := selectWeight(pm, rule.Spec.WeightBasis)
		if w != nil && w.IsPositive() {
			minPerKg := parseOptDec(rule.Spec.TargetMgPerKgMn)
			maxPerKg := parseOptDec(rule.Spec.TargetMgPerKgMx)
			if minPerKg != nil && maxPerKg != nil {
				low := w.Mul(*minPerKg).Round(0)
				high := w.Mul(*maxPerKg).Round(0)
				capped := false
				if maxSingleMg != nil && high.GreaterThan(*maxSingleMg) {
					high = *maxSingleMg
					capped = true
				}
				if maxSingleMg != nil && low.GreaterThan(*maxSingleMg) {
					low = *maxSingleMg
				}
				recRange := fmt.Sprintf("%s-%s mg per dose (%s-%s mg/kg %s)", low.String(), high.String(), minPerKg.String(), maxPerKg.String(), rule.Spec.WeightBasis)
				if capped {
					recRange += fmt.Sprintf(" [capped at %s mg/dose]", maxSingleMg.String())
				}
				// Only emit weight-based alert when a prescribed single dose falls outside range or exceeds cap.
				if order.Dose != nil {
					if singleMg, ok := toMilligrams(order.Dose.Value, order.Dose.UCUM); ok {
						if singleMg.GreaterThan(high) || singleMg.LessThan(low) {
							out = append(out, Alert{
								RuleID:             rule.RuleID,
								DrugName:           order.DisplayName,
								SubstanceName:      rule.SubstanceName,
								Severity:           ddi.SeverityModerate,
								Category:           "weight_based_guidance",
								RecommendedRangeMg: recRange,
								Guidance:           fmt.Sprintf("Prescribed single dose %s mg is outside weight-based target (%s).", singleMg.Round(1).String(), recRange),
								Citations:          rule.Citations,
							})
						}
					}
				}
			}
		}
	}

	// 3. Single-dose and daily-dose ceiling checks (including renal-capped daily ceiling).
	if order.Dose != nil {
		if singleMg, ok := toMilligrams(order.Dose.Value, order.Dose.UCUM); ok {
			if maxSingleMg != nil && singleMg.GreaterThan(*maxSingleMg) {
				out = append(out, Alert{
					RuleID:        rule.RuleID,
					DrugName:      order.DisplayName,
					SubstanceName: rule.SubstanceName,
					Severity:      ddi.SeverityMajor,
					Category:      "max_single_dose_exceeded",
					Guidance:      fmt.Sprintf("Prescribed single dose %s mg exceeds maximum single dose of %s mg.", singleMg.Round(1).String(), maxSingleMg.String()),
					Citations:     rule.Citations,
				})
			}
			if dosesPerDay, ok := frequencyPerDay(order.Dose.Frequency); ok && effectiveMaxDailyMg != nil {
				dailyMg := singleMg.Mul(dosesPerDay)
				if dailyMg.GreaterThan(*effectiveMaxDailyMg) {
					d := dailyMg.Round(1)
					m := *effectiveMaxDailyMg
					out = append(out, Alert{
						RuleID:            rule.RuleID,
						DrugName:          order.DisplayName,
						SubstanceName:     rule.SubstanceName,
						Severity:          ddi.SeverityMajor,
						Category:          "max_daily_dose_exceeded",
						PrescribedDailyMg: &d,
						MaxAllowedDailyMg: &m,
						Guidance:          fmt.Sprintf("Prescribed total daily dose %s mg/day exceeds maximum allowed %s mg/day for this patient.", d.String(), m.String()),
						Citations:         rule.Citations,
					})
				}
			}
		}
	}

	return out
}

func selectRenalMetric(pm *metrics.PatientMetrics, metric string) (string, *decimal.Decimal) {
	switch strings.ToUpper(metric) {
	case "EGFR":
		if pm.EGFR != nil {
			return "eGFR (CKD-EPI 2021)", &pm.EGFR.Value
		}
	case "CRCL":
		if pm.CrCl != nil {
			return "CrCl (Cockcroft-Gault)", &pm.CrCl.Value
		}
	}
	return "", nil
}

func selectWeight(pm *metrics.PatientMetrics, basis string) *decimal.Decimal {
	switch strings.ToUpper(basis) {
	case "ABW":
		return &pm.ABWKg
	case "IBW":
		return &pm.IBWKg
	case "ADJBW":
		return &pm.AdjBWKg
	default:
		return nil
	}
}

func inRenalTier(val decimal.Decimal, t RenalTier) bool {
	if minVal := parseOptDec(t.MinInclusive); minVal != nil && val.LessThan(*minVal) {
		return false
	}
	if maxVal := parseOptDec(t.MaxExclusive); maxVal != nil && !val.LessThan(*maxVal) {
		return false
	}
	return true
}

func toMilligrams(val decimal.Decimal, ucum string) (decimal.Decimal, bool) {
	switch strings.TrimSpace(ucum) {
	case "mg":
		return val, true
	case "g":
		return val.Mul(decimal.NewFromInt(1000)), true
	case "ug", "mcg":
		return val.Div(decimal.NewFromInt(1000)), true
	default:
		return decimal.Zero, false
	}
}

func frequencyPerDay(freq string) (decimal.Decimal, bool) {
	switch strings.ToUpper(strings.TrimSpace(freq)) {
	case "QD", "Q24H", "DAILY", "ONCE":
		return decimal.NewFromInt(1), true
	case "BID", "Q12H":
		return decimal.NewFromInt(2), true
	case "TID", "Q8H":
		return decimal.NewFromInt(3), true
	case "QID", "Q6H":
		return decimal.NewFromInt(4), true
	case "Q4H":
		return decimal.NewFromInt(6), true
	default:
		return decimal.Zero, false
	}
}

func parseOptDec(raw string) *decimal.Decimal {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return nil
	}
	return &d
}
