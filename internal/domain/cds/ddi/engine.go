package ddi

import (
	"encoding/json"
	"sort"
	"strings"
)

type Severity string

const (
	SeverityNone            Severity = "none"
	SeverityMinor           Severity = "minor"
	SeverityModerate        Severity = "moderate"
	SeverityMajor           Severity = "major"
	SeverityContraindicated Severity = "contraindicated"
)

func SeverityRank(s Severity) int {
	switch s {
	case SeverityContraindicated:
		return 4
	case SeverityMajor:
		return 3
	case SeverityModerate:
		return 2
	case SeverityMinor:
		return 1
	default:
		return 0
	}
}

// MedicationContext represents a resolved medication in a patient's regimen,
// already expanded from product/clinical drug into active moiety UNIIs and ATC classes.
type MedicationContext struct {
	InputCode      string   `json:"input_code"`
	DisplayName    string   `json:"display_name"`
	Route          string   `json:"route"` // normalized uppercase: ORAL, INTRAVENOUS, TOPICAL, OPHTHALMIC
	SubstanceUNIIs []string `json:"substance_uniis"`
	ATCCodes       []string `json:"atc_codes"`
}

type UnmappedInput struct {
	Field  string `json:"field"`
	System string `json:"system"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

type Citation struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	URL    string `json:"url,omitempty"`
	PMID   string `json:"pmid,omitempty"`
}

type Selector struct {
	Label         string   `json:"label,omitempty"`
	Type          string   `json:"type"` // "substance_unii" | "class_atc_prefix"
	Values        []string `json:"values"`
	Routes        []string `json:"routes,omitempty"`
	ExcludeRoutes []string `json:"exclude_routes,omitempty"`
}

type MatchSpec struct {
	Precipitant    *Selector  `json:"precipitant,omitempty"`
	Object         *Selector  `json:"object,omitempty"`
	RequiredGroups []Selector `json:"required_groups,omitempty"`
}

type Rule struct {
	RuleID            string     `json:"rule_id"`
	RuleKind          string     `json:"rule_kind"` // pair | class_pair | cyp_mechanism | multi_drug
	Severity          Severity   `json:"severity"`
	EvidenceLevel     string     `json:"evidence_level"`
	MechanismCategory string     `json:"mechanism_category"`
	Directionality    string     `json:"directionality"` // directed | symmetric | group
	MatchSpec         MatchSpec  `json:"match_spec"`
	ClinicalEffects   string     `json:"clinical_effects"`
	Management        string     `json:"management"`
	Citations         []Citation `json:"citations"`
}

type Alert struct {
	RuleID            string     `json:"rule_id"`
	RuleKind          string     `json:"rule_kind"`
	Severity          Severity   `json:"severity"`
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

type EvaluationResult struct {
	IncompleteEvaluation bool            `json:"incomplete_evaluation"`
	UnmappedInputs       []UnmappedInput `json:"unmapped_inputs"`
	HighestSeverity      Severity        `json:"highest_severity"`
	TotalFound           int             `json:"total_found"`
	Alerts               []Alert         `json:"alerts"`
}

// ParseRuleSpec unmarshals stored JSONB match_spec and citations into a typed Rule.
func ParseRuleSpec(matchJSON, citJSON []byte) (MatchSpec, []Citation, error) {
	var ms MatchSpec
	if err := json.Unmarshal(matchJSON, &ms); err != nil {
		return MatchSpec{}, nil, err
	}
	var cits []Citation
	if len(citJSON) > 0 {
		if err := json.Unmarshal(citJSON, &cits); err != nil {
			return MatchSpec{}, nil, err
		}
	}
	return ms, cits, nil
}

// Evaluate is a pure, deterministic, I/O-free DDI engine.
// Clean regimens strictly return HighestSeverity="none" (never "minor").
func Evaluate(meds []MedicationContext, rules []Rule, unmapped []UnmappedInput) EvaluationResult {
	if unmapped == nil {
		unmapped = []UnmappedInput{}
	}
	alerts := []Alert{}

	for _, rule := range rules {
		switch rule.RuleKind {
		case "pair", "class_pair", "cyp_mechanism":
			if rule.MatchSpec.Precipitant == nil || rule.MatchSpec.Object == nil {
				continue
			}
			var precipitants, objects []int
			for idx, m := range meds {
				if matchesSelector(m, *rule.MatchSpec.Precipitant) {
					precipitants = append(precipitants, idx)
				}
				if matchesSelector(m, *rule.MatchSpec.Object) {
					objects = append(objects, idx)
				}
			}
			// Require at least one distinct pair (precipitant != object)
			pNames, oNames, involved := collectDistinctPairs(meds, precipitants, objects)
			if len(involved) >= 2 {
				alerts = append(alerts, Alert{
					RuleID:            rule.RuleID,
					RuleKind:          rule.RuleKind,
					Severity:          rule.Severity,
					EvidenceLevel:     rule.EvidenceLevel,
					MechanismCategory: rule.MechanismCategory,
					Directionality:    rule.Directionality,
					PrecipitantDrugs:  pNames,
					ObjectDrugs:       oNames,
					InvolvedDrugs:     involved,
					ClinicalEffects:   rule.ClinicalEffects,
					Management:        rule.Management,
					Citations:         rule.Citations,
				})
			}

		case "multi_drug":
			if len(rule.MatchSpec.RequiredGroups) < 2 {
				continue
			}
			matchedByGroup := make([][]int, len(rule.MatchSpec.RequiredGroups))
			allMatched := true
			for gi, sel := range rule.MatchSpec.RequiredGroups {
				for idx, m := range meds {
					if matchesSelector(m, sel) {
						matchedByGroup[gi] = append(matchedByGroup[gi], idx)
					}
				}
				if len(matchedByGroup[gi]) == 0 {
					allMatched = false
					break
				}
			}
			if !allMatched {
				continue
			}
			// Ensure a distinct assignment across all required groups exists
			if assignment, ok := findDistinctAssignment(matchedByGroup, 0, map[int]bool{}); ok {
				involved := make([]string, 0, len(assignment))
				seen := map[string]bool{}
				for _, idx := range assignment {
					name := meds[idx].DisplayName
					if !seen[name] {
						seen[name] = true
						involved = append(involved, name)
					}
				}
				sort.Strings(involved)
				alerts = append(alerts, Alert{
					RuleID:            rule.RuleID,
					RuleKind:          rule.RuleKind,
					Severity:          rule.Severity,
					EvidenceLevel:     rule.EvidenceLevel,
					MechanismCategory: rule.MechanismCategory,
					Directionality:    rule.Directionality,
					InvolvedDrugs:     involved,
					ClinicalEffects:   rule.ClinicalEffects,
					Management:        rule.Management,
					Citations:         rule.Citations,
				})
			}
		}
	}

	// Sort alerts by severity descending, then rule_id ascending for deterministic output
	sort.Slice(alerts, func(i, j int) bool {
		ri, rj := SeverityRank(alerts[i].Severity), SeverityRank(alerts[j].Severity)
		if ri != rj {
			return ri > rj
		}
		return alerts[i].RuleID < alerts[j].RuleID
	})

	highest := SeverityNone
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

func matchesSelector(m MedicationContext, sel Selector) bool {
	route := strings.ToUpper(strings.TrimSpace(m.Route))

	if len(sel.Routes) > 0 && !containsUpper(sel.Routes, route) {
		return false
	}
	if len(sel.ExcludeRoutes) > 0 && containsUpper(sel.ExcludeRoutes, route) {
		return false
	}

	switch sel.Type {
	case "substance_unii":
		for _, u := range m.SubstanceUNIIs {
			if containsUpper(sel.Values, u) {
				return true
			}
		}
	case "class_atc_prefix":
		for _, atc := range m.ATCCodes {
			upperATC := strings.ToUpper(atc)
			for _, prefix := range sel.Values {
				if strings.HasPrefix(upperATC, strings.ToUpper(prefix)) {
					return true
				}
			}
		}
	}
	return false
}

func containsUpper(list []string, target string) bool {
	t := strings.ToUpper(target)
	for _, item := range list {
		if strings.ToUpper(item) == t {
			return true
		}
	}
	return false
}

func collectDistinctPairs(meds []MedicationContext, precipitants, objects []int) ([]string, []string, []string) {
	pSet, oSet, allSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, pi := range precipitants {
		for _, oi := range objects {
			if pi == oi {
				continue
			}
			pName, oName := meds[pi].DisplayName, meds[oi].DisplayName
			pSet[pName] = true
			oSet[oName] = true
			allSet[pName] = true
			allSet[oName] = true
		}
	}
	return sortedKeys(pSet), sortedKeys(oSet), sortedKeys(allSet)
}

func findDistinctAssignment(groups [][]int, depth int, used map[int]bool) ([]int, bool) {
	if depth == len(groups) {
		return []int{}, true
	}
	for _, idx := range groups[depth] {
		if used[idx] {
			continue
		}
		used[idx] = true
		if rest, ok := findDistinctAssignment(groups, depth+1, used); ok {
			return append([]int{idx}, rest...), true
		}
		delete(used, idx)
	}
	return nil, false
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
