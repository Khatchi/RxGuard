package duplication

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

// DuplicationType distinguishes exact active-moiety overlap from therapeutic-class duplication.
type DuplicationType string

const (
	TypeExactIngredient  DuplicationType = "exact_ingredient"
	TypeTherapeuticClass DuplicationType = "therapeutic_class"
)

// IngredientRef identifies one canonical active moiety belonging to a medication.
type IngredientRef struct {
	UNII string `json:"unii,omitempty"`
	INN  string `json:"inn,omitempty"`
	Name string `json:"name,omitempty"`
}

// MedicationContext represents a resolved medication prepared for pure-Go duplication screening.
type MedicationContext struct {
	InputCode      string          `json:"input_code"`
	DisplayName    string          `json:"display_name"`
	Route          string          `json:"route"`
	Ingredients    []IngredientRef `json:"ingredients,omitempty"`
	SubstanceUNIIs []string        `json:"substance_uniis,omitempty"`
	SubstanceINNs  []string        `json:"substance_inns,omitempty"`
	ATCCodes       []string        `json:"atc_codes,omitempty"`
}

// MatchSpec defines how a therapeutic-class duplication rule matches medications across
// curated WHO ATC / UNII catalogs and bulk openFDA INN-only records.
type MatchSpec struct {
	ATCPrefixes   []string `json:"atc_prefixes,omitempty"`
	UNIIList      []string `json:"unii_list,omitempty"`
	INNList       []string `json:"inn_list,omitempty"`
	Routes        []string `json:"routes,omitempty"`
	ExcludeRoutes []string `json:"exclude_routes,omitempty"`
}

// Rule defines one compiled therapeutic-class duplication guardrail loaded from a dataset snapshot.
type Rule struct {
	RuleID            string         `json:"rule_id"`
	ClassLabel        string         `json:"class_label"`
	Severity          ddi.Severity   `json:"severity"`
	MaxAllowed        int            `json:"max_allowed"`
	MatchSpec         MatchSpec      `json:"match_spec"`
	ClinicalRationale string         `json:"clinical_rationale"`
	Management        string         `json:"management"`
	Citations         []ddi.Citation `json:"citations"`
}

// Alert represents a single exact-ingredient or therapeutic-class duplication finding.
type Alert struct {
	RuleID            string          `json:"rule_id"`
	DuplicationType   DuplicationType `json:"duplication_type"`
	ClassLabel        string          `json:"class_label"`
	Severity          ddi.Severity    `json:"severity"`
	SharedMoiety      string          `json:"shared_moiety,omitempty"`
	InvolvedDrugs     []string        `json:"involved_drugs"`
	ClinicalRationale string          `json:"clinical_rationale"`
	Management        string          `json:"management"`
	Citations         []ddi.Citation  `json:"citations"`
}

// Result is the deterministic output of therapeutic duplication evaluation.
type Result struct {
	IncompleteEvaluation bool                `json:"incomplete_evaluation"`
	UnmappedInputs       []ddi.UnmappedInput `json:"unmapped_inputs"`
	HighestSeverity      ddi.Severity        `json:"highest_severity"`
	TotalFound           int                 `json:"total_found"`
	Alerts               []Alert             `json:"alerts"`
}

// ParseRuleSpec unmarshals JSONB match_spec and citations columns from PostgreSQL.
func ParseRuleSpec(specJSON, citJSON []byte) (MatchSpec, []ddi.Citation, error) {
	var spec MatchSpec
	if err := json.Unmarshal(specJSON, &spec); err != nil {
		return MatchSpec{}, nil, fmt.Errorf("parse duplication match_spec: %w", err)
	}
	var cits []ddi.Citation
	if len(citJSON) > 0 {
		if err := json.Unmarshal(citJSON, &cits); err != nil {
			return MatchSpec{}, nil, fmt.Errorf("parse duplication citations: %w", err)
		}
	}
	if cits == nil {
		cits = []ddi.Citation{}
	}
	return spec, cits, nil
}

// Evaluate runs deterministic, zero-I/O exact active-ingredient and therapeutic-class
// duplication screening across a medication list.
func Evaluate(meds []MedicationContext, rules []Rule, unmapped []ddi.UnmappedInput) Result {
	if unmapped == nil {
		unmapped = []ddi.UnmappedInput{}
	}

	alerts := []Alert{}
	exactCoveredSets := make([]map[int]struct{}, 0)

	// Pass 1: Exact active-moiety duplication across all distinct regimen entries
	// (catches hidden duplicates inside combination products such as Augmentin + Amoxicillin).
	type moietyBucket struct {
		displayName string
		medIndices  []int
		seenIdx     map[int]struct{}
	}
	buckets := map[string]*moietyBucket{}
	bucketKeys := []string{}

	for idx, m := range meds {
		for _, moiety := range extractMoieties(m) {
			b, ok := buckets[moiety.key]
			if !ok {
				b = &moietyBucket{
					displayName: moiety.label,
					seenIdx:     map[int]struct{}{},
				}
				buckets[moiety.key] = b
				bucketKeys = append(bucketKeys, moiety.key)
			}
			if _, dup := b.seenIdx[idx]; !dup {
				b.seenIdx[idx] = struct{}{}
				b.medIndices = append(b.medIndices, idx)
			}
		}
	}
	slices.Sort(bucketKeys)

	for _, key := range bucketKeys {
		b := buckets[key]
		if len(b.medIndices) < 2 {
			continue
		}
		sev, rationale := classifyExactSeverity(meds, b.medIndices, b.displayName)
		involved := make([]string, 0, len(b.medIndices))
		for _, i := range b.medIndices {
			involved = append(involved, meds[i].DisplayName)
		}
		exactCoveredSets = append(exactCoveredSets, b.seenIdx)
		alerts = append(alerts, Alert{
			RuleID:            "DUP-EXACT-" + slugify(key),
			DuplicationType:   TypeExactIngredient,
			ClassLabel:        "Exact Active Ingredient Duplication",
			Severity:          sev,
			SharedMoiety:      b.displayName,
			InvolvedDrugs:     involved,
			ClinicalRationale: rationale,
			Management:        fmt.Sprintf("Verify whether duplicate %s therapy is intentional (e.g., split-strength titration); otherwise discontinue redundant product to prevent additive toxicity or overdose.", b.displayName),
			Citations:         []ddi.Citation{},
		})
	}

	// Pass 2: Rule-driven therapeutic-class duplication with route filtering and
	// alert-fatigue suppression when the exact same pair already fired an exact-ingredient alert.
	for _, rule := range rules {
		maxAllowed := rule.MaxAllowed
		if maxAllowed < 1 {
			maxAllowed = 1
		}
		matchedIndices := make([]int, 0)
		for idx, m := range meds {
			if matchesRule(m, rule.MatchSpec) {
				matchedIndices = append(matchedIndices, idx)
			}
		}
		if len(matchedIndices) <= maxAllowed {
			continue
		}
		if isSubsetOfAny(matchedIndices, exactCoveredSets) {
			continue
		}

		involved := make([]string, 0, len(matchedIndices))
		for _, i := range matchedIndices {
			involved = append(involved, meds[i].DisplayName)
		}
		cits := rule.Citations
		if cits == nil {
			cits = []ddi.Citation{}
		}
		alerts = append(alerts, Alert{
			RuleID:            rule.RuleID,
			DuplicationType:   TypeTherapeuticClass,
			ClassLabel:        rule.ClassLabel,
			Severity:          rule.Severity,
			InvolvedDrugs:     involved,
			ClinicalRationale: rule.ClinicalRationale,
			Management:        rule.Management,
			Citations:         cits,
		})
	}

	slices.SortFunc(alerts, func(a, b Alert) int {
		return cmp.Or(
			cmp.Compare(ddi.SeverityRank(b.Severity), ddi.SeverityRank(a.Severity)),
			cmp.Compare(typePriority(a.DuplicationType), typePriority(b.DuplicationType)),
			cmp.Compare(a.RuleID, b.RuleID),
		)
	})

	highest := ddi.SeverityNone
	for _, a := range alerts {
		if ddi.SeverityRank(a.Severity) > ddi.SeverityRank(highest) {
			highest = a.Severity
		}
	}

	return Result{
		IncompleteEvaluation: len(unmapped) > 0,
		UnmappedInputs:       unmapped,
		HighestSeverity:      highest,
		TotalFound:           len(alerts),
		Alerts:               alerts,
	}
}

type moietyKey struct {
	key   string
	label string
}

// extractMoieties builds canonical active-moiety keys for one medication.
// Normalized INN is preferred when present so curated and bulk openFDA entries without UNIIs still reconcile.
func extractMoieties(m MedicationContext) []moietyKey {
	seen := map[string]struct{}{}
	out := make([]moietyKey, 0, len(m.Ingredients)+len(m.SubstanceINNs)+len(m.SubstanceUNIIs))

	add := func(key, label string) {
		if key == "" {
			return
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		if label == "" {
			label = key
		}
		out = append(out, moietyKey{key: key, label: label})
	}

	if len(m.Ingredients) > 0 {
		for _, ing := range m.Ingredients {
			inn := normalizeToken(ing.INN)
			unii := strings.ToUpper(strings.TrimSpace(ing.UNII))
			label := strings.TrimSpace(ing.Name)
			if inn != "" {
				if label == "" {
					label = inn
				}
				add("inn:"+inn, label)
			} else if unii != "" {
				if label == "" {
					label = unii
				}
				add("unii:"+unii, label)
			}
		}
		return out
	}

	if len(m.SubstanceINNs) > 0 {
		for _, raw := range m.SubstanceINNs {
			inn := normalizeToken(raw)
			if inn != "" {
				add("inn:"+inn, strings.TrimSpace(raw))
			}
		}
		return out
	}

	for _, raw := range m.SubstanceUNIIs {
		unii := strings.ToUpper(strings.TrimSpace(raw))
		if unii != "" {
			add("unii:"+unii, unii)
		}
	}
	return out
}

// classifyExactSeverity adjusts exact-ingredient duplication severity by systemic vs. localized route.
func classifyExactSeverity(meds []MedicationContext, indices []int, moietyName string) (ddi.Severity, string) {
	systemicCount := 0
	localizedCount := 0
	for _, i := range indices {
		if isLocalizedRoute(meds[i].Route) {
			localizedCount++
		} else {
			systemicCount++
		}
	}
	switch {
	case systemicCount >= 2:
		return ddi.SeverityMajor, fmt.Sprintf("Multiple systemic medications contain the same active ingredient (%s), creating cumulative dose and toxicity risk.", moietyName)
	case systemicCount >= 1 && localizedCount >= 1:
		return ddi.SeverityModerate, fmt.Sprintf("Concurrent systemic and localized formulations contain %s; additive systemic absorption may increase adverse effects.", moietyName)
	default:
		return ddi.SeverityMinor, fmt.Sprintf("Multiple localized products contain %s; confirm whether concurrent topical/local application is intended.", moietyName)
	}
}

func isLocalizedRoute(route string) bool {
	switch strings.ToUpper(strings.TrimSpace(route)) {
	case "TOPICAL", "OPHTHALMIC", "OTIC":
		return true
	default:
		return false
	}
}

func matchesRule(m MedicationContext, spec MatchSpec) bool {
	route := strings.ToUpper(strings.TrimSpace(m.Route))
	if len(spec.Routes) > 0 {
		ok := false
		for _, allowed := range spec.Routes {
			if strings.EqualFold(route, strings.TrimSpace(allowed)) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, ex := range spec.ExcludeRoutes {
		if route != "" && strings.EqualFold(route, strings.TrimSpace(ex)) {
			return false
		}
	}

	for _, prefix := range spec.ATCPrefixes {
		p := strings.ToUpper(strings.TrimSpace(prefix))
		if p == "" {
			continue
		}
		for _, atc := range m.ATCCodes {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(atc)), p) {
				return true
			}
		}
	}

	for _, targetUNII := range spec.UNIIList {
		tu := strings.ToUpper(strings.TrimSpace(targetUNII))
		if tu == "" {
			continue
		}
		for _, u := range m.SubstanceUNIIs {
			if strings.EqualFold(strings.TrimSpace(u), tu) {
				return true
			}
		}
		for _, ing := range m.Ingredients {
			if strings.EqualFold(strings.TrimSpace(ing.UNII), tu) {
				return true
			}
		}
	}

	for _, targetINN := range spec.INNList {
		ti := normalizeToken(targetINN)
		if ti == "" {
			continue
		}
		for _, inn := range m.SubstanceINNs {
			if normalizeToken(inn) == ti {
				return true
			}
		}
		for _, ing := range m.Ingredients {
			if normalizeToken(ing.INN) == ti {
				return true
			}
		}
	}

	return false
}

func isSubsetOfAny(indices []int, sets []map[int]struct{}) bool {
	for _, s := range sets {
		allIn := true
		for _, idx := range indices {
			if _, ok := s[idx]; !ok {
				allIn = false
				break
			}
		}
		if allIn {
			return true
		}
	}
	return false
}

func typePriority(t DuplicationType) int {
	if t == TypeExactIngredient {
		return 0
	}
	return 1
}

func normalizeToken(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.Join(strings.Fields(s), " ")))
}

func slugify(key string) string {
	k := strings.TrimPrefix(strings.TrimPrefix(key, "inn:"), "unii:")
	k = strings.ToUpper(strings.TrimSpace(k))
	var b strings.Builder
	for _, r := range k {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}
