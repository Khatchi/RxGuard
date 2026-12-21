package allergy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

type RiskLevel string

const (
	RiskNegligible RiskLevel = "negligible"
	RiskLow        RiskLevel = "low"
	RiskModerate   RiskLevel = "moderate"
	RiskHigh       RiskLevel = "high"
)

func RiskRank(r RiskLevel) int {
	switch r {
	case RiskHigh:
		return 4
	case RiskModerate:
		return 3
	case RiskLow:
		return 2
	case RiskNegligible:
		return 1
	default:
		return 0
	}
}

func ParseRiskLevel(raw string) (RiskLevel, bool) {
	switch RiskLevel(strings.ToLower(strings.TrimSpace(raw))) {
	case "", RiskNegligible:
		return RiskNegligible, true
	case RiskLow:
		return RiskLow, true
	case RiskModerate:
		return RiskModerate, true
	case RiskHigh:
		return RiskHigh, true
	default:
		return "", false
	}
}

type ReactionType string

const (
	ReactionIgEAnaphylaxis  ReactionType = "ige_anaphylaxis"
	ReactionIgEUrticaria    ReactionType = "ige_urticaria"
	ReactionDelayedSCAR     ReactionType = "delayed_scar" // SJS/TEN, DRESS, AGEP
	ReactionSJSTEN          ReactionType = "sjs_ten"
	ReactionDRESS           ReactionType = "dress"
	ReactionSevereDelayed   ReactionType = "severe_delayed"
	ReactionNonIgEIntol     ReactionType = "non_ige_intolerance"
	ReactionUnknown         ReactionType = "unknown"
)

// isSevereDelayedNonIgE returns true for life-threatening T-cell mediated reactions
// (SJS/TEN, DRESS, SCAR) where R1 side-chain reassurance MUST NOT be applied.
func isSevereDelayedNonIgE(rt ReactionType) bool {
	switch ReactionType(strings.ToLower(strings.TrimSpace(string(rt)))) {
	case ReactionDelayedSCAR, ReactionSJSTEN, ReactionDRESS, ReactionSevereDelayed:
		return true
	default:
		return false
	}
}

func isIntoleranceOnly(rt ReactionType) bool {
	return ReactionType(strings.ToLower(strings.TrimSpace(string(rt)))) == ReactionNonIgEIntol
}

// SeverityInfo is used for explicit clinical reassurance (e.g., negligible R1 cross-reactivity)
// and intentionally ranks 0 so it never raises summary.highest_severity above "none".
const SeverityInfo ddi.Severity = "info"

type AllergyContext struct {
	InputCode     string       `json:"input_code"`
	AllergenName  string       `json:"allergen_name"`
	SubstanceUNII string       `json:"substance_unii"`
	R1Groups      []string     `json:"r1_groups"`
	ReactionType  ReactionType `json:"reaction_type"`
}

type MedicationContext struct {
	InputCode      string   `json:"input_code"`
	DisplayName    string   `json:"display_name"`
	SubstanceUNIIs []string `json:"substance_uniis"`
	R1Groups       []string `json:"r1_groups"`
}

type CrossReactivityRule struct {
	RuleID            string         `json:"rule_id"`
	AllergenGroupCode string         `json:"allergen_group_code"`
	TargetGroupCode   string         `json:"target_group_code"`
	Mechanism         string         `json:"mechanism"`
	RiskLevel         RiskLevel      `json:"risk_level"`
	Guidance          string         `json:"guidance"`
	Citations         []ddi.Citation `json:"citations"`
}

type Alert struct {
	RuleID       string         `json:"rule_id"`
	AllergenName string         `json:"allergen_name"`
	DrugName     string         `json:"drug_name"`
	ReactionType ReactionType   `json:"reaction_type"`
	Mechanism    string         `json:"mechanism"` // EXACT_MOIETY | R1_SIDE_CHAIN | SEVERE_DELAYED_CLASS_ESCALATION
	RiskLevel    RiskLevel      `json:"risk_level"`
	Severity     ddi.Severity   `json:"severity"`
	Rationale    string         `json:"rationale"`
	Guidance     string         `json:"guidance"`
	Citations    []ddi.Citation `json:"citations,omitempty"`
}

type Options struct {
	MinRiskLevel RiskLevel // default: RiskNegligible (includes negligible reassurances unless filtered)
}

type EvaluationResult struct {
	IncompleteEvaluation bool                `json:"incomplete_evaluation"`
	UnmappedInputs       []ddi.UnmappedInput `json:"unmapped_inputs"`
	HighestSeverity      ddi.Severity        `json:"highest_severity"`
	TotalFound           int                 `json:"total_found"`
	Alerts               []Alert             `json:"alerts"`
}

func ParseCitations(citJSON []byte) ([]ddi.Citation, error) {
	var cits []ddi.Citation
	if len(citJSON) == 0 {
		return cits, nil
	}
	err := json.Unmarshal(citJSON, &cits)
	return cits, err
}

// Evaluate checks exact active-moiety matches (including combination drugs) and R1 side-chain
// cross-reactivity rules. Negligible R1 matches are returned as severity="info" with rationale
// unless the patient has a severe delayed non-IgE history (SJS/TEN, DRESS, SCAR), which always escalates.
func Evaluate(meds []MedicationContext, allergies []AllergyContext, rules []CrossReactivityRule, unmapped []ddi.UnmappedInput, opts Options) EvaluationResult {
	if unmapped == nil {
		unmapped = []ddi.UnmappedInput{}
	}
	minRisk := opts.MinRiskLevel
	if minRisk == "" {
		minRisk = RiskNegligible
	}
	minRank := RiskRank(minRisk)

	alerts := []Alert{}

	for _, al := range allergies {
		rt := al.ReactionType
		if rt == "" {
			rt = ReactionUnknown
		}

		for _, med := range meds {
			// 1. Exact active-moiety match (catches combination drugs like Augmentin -> Amoxicillin).
			if slices.ContainsFunc(med.SubstanceUNIIs, func(u string) bool {
				return strings.EqualFold(u, al.SubstanceUNII)
			}) {
				sev := ddi.SeverityContraindicated
				risk := RiskHigh
				guidance := fmt.Sprintf("Avoid %s: contains %s, which matches documented patient allergy.", med.DisplayName, al.AllergenName)
				if isIntoleranceOnly(rt) {
					sev = ddi.SeverityModerate
					risk = RiskModerate
					guidance = fmt.Sprintf("Documented non-IgE intolerance to %s; assess symptom severity and consider alternatives or supportive management.", al.AllergenName)
				}
				if RiskRank(risk) >= minRank {
					alerts = append(alerts, Alert{
						RuleID:       "ALLERGY-EXACT-MOIETY",
						AllergenName: al.AllergenName,
						DrugName:     med.DisplayName,
						ReactionType: rt,
						Mechanism:    "EXACT_MOIETY",
						RiskLevel:    risk,
						Severity:     sev,
						Rationale:    "Direct active ingredient match",
						Guidance:     guidance,
					})
				}
				continue
			}

			// 2. Structural R1 side-chain cross-reactivity rules.
			for _, rule := range rules {
				if !hasGroup(al.R1Groups, rule.AllergenGroupCode) || !hasGroup(med.R1Groups, rule.TargetGroupCode) {
					continue
				}

				alert := buildCrossReactivityAlert(al, med, rt, rule)
				if RiskRank(alert.RiskLevel) >= minRank {
					alerts = append(alerts, alert)
				}
			}
		}
	}

	slices.SortFunc(alerts, func(a, b Alert) int {
		return cmp.Or(
			cmp.Compare(ddi.SeverityRank(b.Severity), ddi.SeverityRank(a.Severity)),
			cmp.Compare(RiskRank(b.RiskLevel), RiskRank(a.RiskLevel)),
			cmp.Compare(a.RuleID, b.RuleID),
			cmp.Compare(a.DrugName, b.DrugName),
		)
	})

	// Info-only (negligible) findings intentionally do NOT elevate highest_severity above "none".
	highest := ddi.SeverityNone
	for _, a := range alerts {
		if ddi.SeverityRank(a.Severity) > ddi.SeverityRank(highest) {
			highest = a.Severity
		}
	}

	return EvaluationResult{
		IncompleteEvaluation: len(unmapped) > 0,
		UnmappedInputs:       unmapped,
		HighestSeverity:      highest,
		TotalFound:           len(alerts),
		Alerts:               alerts,
	}
}

func buildCrossReactivityAlert(al AllergyContext, med MedicationContext, rt ReactionType, rule CrossReactivityRule) Alert {
	// Clinical safety constraint: severe delayed non-IgE reactions (SJS/TEN, DRESS, SCAR)
	// must NEVER be downgraded to negligible based on dissimilar R1 side chains.
	if isSevereDelayedNonIgE(rt) {
		return Alert{
			RuleID:       rule.RuleID,
			AllergenName: al.AllergenName,
			DrugName:     med.DisplayName,
			ReactionType: rt,
			Mechanism:    "SEVERE_DELAYED_CLASS_ESCALATION",
			RiskLevel:    RiskHigh,
			Severity:     ddi.SeverityContraindicated,
			Rationale:    "Severe delayed non-IgE reaction history (SJS/TEN, DRESS, SCAR): R1 side-chain reassurance does not apply",
			Guidance:     "Avoid all related beta-lactam agents in patients with history of SJS/TEN, DRESS, or severe delayed cutaneous adverse reactions; consult allergy/immunology.",
			Citations:    rule.Citations,
		}
	}

	if rule.RiskLevel == RiskNegligible {
		return Alert{
			RuleID:       rule.RuleID,
			AllergenName: al.AllergenName,
			DrugName:     med.DisplayName,
			ReactionType: rt,
			Mechanism:    rule.Mechanism,
			RiskLevel:    RiskNegligible,
			Severity:     SeverityInfo,
			Rationale:    "Dissimilar R1 side chain",
			Guidance:     rule.Guidance,
			Citations:    rule.Citations,
		}
	}

	sev := riskToSeverity(rule.RiskLevel, rt)
	return Alert{
		RuleID:       rule.RuleID,
		AllergenName: al.AllergenName,
		DrugName:     med.DisplayName,
		ReactionType: rt,
		Mechanism:    rule.Mechanism,
		RiskLevel:    rule.RiskLevel,
		Severity:     sev,
		Rationale:    "Shared or similar R1 side chain",
		Guidance:     rule.Guidance,
		Citations:    rule.Citations,
	}
}

func riskToSeverity(risk RiskLevel, rt ReactionType) ddi.Severity {
	if isIntoleranceOnly(rt) {
		return ddi.SeverityMinor
	}
	switch risk {
	case RiskHigh:
		if rt == ReactionIgEAnaphylaxis {
			return ddi.SeverityContraindicated
		}
		return ddi.SeverityMajor
	case RiskModerate:
		return ddi.SeverityModerate
	case RiskLow:
		return ddi.SeverityMinor
	default:
		return SeverityInfo
	}
}

func hasGroup(groups []string, code string) bool {
	return slices.ContainsFunc(groups, func(g string) bool {
		return strings.EqualFold(g, code)
	})
}
