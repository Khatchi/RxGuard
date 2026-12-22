package pgx

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

type GenotypeInput struct {
	Gene      string `json:"gene"`      // e.g. CYP2C19, SLCO1B1, CYP2C9
	Phenotype string `json:"phenotype"` // e.g. "Poor Metabolizer" or shorthand "PM"
}

type MedicationContext struct {
	InputCode      string   `json:"input_code"`
	DisplayName    string   `json:"display_name"`
	SubstanceUNIIs []string `json:"substance_uniis"`
}

type Rule struct {
	RuleID         string         `json:"rule_id"`
	Gene           string         `json:"gene"`
	Phenotype      string         `json:"phenotype"`
	SubstanceUNII  string         `json:"substance_unii"`
	SubstanceName  string         `json:"substance_name"`
	CPICLevel      string         `json:"cpic_level"` // A, B, C, D
	Implications   string         `json:"implications"`
	Recommendation string         `json:"recommendation"`
	Citations      []ddi.Citation `json:"citations"`
}

type Alert struct {
	RuleID         string         `json:"rule_id"`
	Gene           string         `json:"gene"`
	Phenotype      string         `json:"phenotype"`
	DrugName       string         `json:"drug_name"`
	SubstanceName  string         `json:"substance_name"`
	CPICLevel      string         `json:"cpic_level"`
	Severity       ddi.Severity   `json:"severity"`
	Implications   string         `json:"implications"`
	Recommendation string         `json:"recommendation"`
	Citations      []ddi.Citation `json:"citations"`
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

// NormalizePhenotype expands standard clinical shorthand (PM, IM, UM, PF, DF, NM)
// into canonical CPIC phenotype strings for reliable matching.
func NormalizePhenotype(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PM", "POOR METABOLIZER":
		return "Poor Metabolizer"
	case "IM", "INTERMEDIATE METABOLIZER":
		return "Intermediate Metabolizer"
	case "UM", "ULTRARAPID METABOLIZER":
		return "Ultrarapid Metabolizer"
	case "RM", "RAPID METABOLIZER":
		return "Rapid Metabolizer"
	case "NM", "EM", "NORMAL METABOLIZER", "EXTENSIVE METABOLIZER":
		return "Normal Metabolizer"
	case "PF", "POOR FUNCTION":
		return "Poor Function"
	case "DF", "DECREASED FUNCTION":
		return "Decreased Function"
	case "NF", "NORMAL FUNCTION":
		return "Normal Function"
	default:
		return strings.TrimSpace(raw)
	}
}

// Evaluate matches patient genotypes against CPIC gene-drug rules for all resolved medications.
func Evaluate(meds []MedicationContext, genotypes []GenotypeInput, rules []Rule, unmapped []ddi.UnmappedInput) EvaluationResult {
	if unmapped == nil {
		unmapped = []ddi.UnmappedInput{}
	}
	alerts := []Alert{}

	for _, gt := range genotypes {
		gene := strings.ToUpper(strings.TrimSpace(gt.Gene))
		pheno := NormalizePhenotype(gt.Phenotype)
		if gene == "" || pheno == "" {
			continue
		}

		for _, med := range meds {
			for _, rule := range rules {
				if !strings.EqualFold(rule.Gene, gene) || !strings.EqualFold(NormalizePhenotype(rule.Phenotype), pheno) {
					continue
				}
				if !slices.ContainsFunc(med.SubstanceUNIIs, func(u string) bool {
					return strings.EqualFold(u, rule.SubstanceUNII)
				}) {
					continue
				}

				alerts = append(alerts, Alert{
					RuleID:         rule.RuleID,
					Gene:           rule.Gene,
					Phenotype:      rule.Phenotype,
					DrugName:       med.DisplayName,
					SubstanceName:  rule.SubstanceName,
					CPICLevel:      rule.CPICLevel,
					Severity:       classifySeverity(rule),
					Implications:   rule.Implications,
					Recommendation: rule.Recommendation,
					Citations:      rule.Citations,
				})
			}
		}
	}

	slices.SortFunc(alerts, func(a, b Alert) int {
		return cmp.Or(
			cmp.Compare(ddi.SeverityRank(b.Severity), ddi.SeverityRank(a.Severity)),
			cmp.Compare(a.RuleID, b.RuleID),
			cmp.Compare(a.DrugName, b.DrugName),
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

func classifySeverity(rule Rule) ddi.Severity {
	pheno := NormalizePhenotype(rule.Phenotype)
	recLower := strings.ToLower(rule.Recommendation)

	// Avoid-strongly loss-of-function pairs (e.g., CYP2C19 PM + Clopidogrel, SLCO1B1 PF + Simvastatin).
	if (pheno == "Poor Metabolizer" || pheno == "Poor Function") && strings.Contains(recLower, "avoid") {
		return ddi.SeverityContraindicated
	}
	if pheno == "Poor Metabolizer" || pheno == "Intermediate Metabolizer" || pheno == "Decreased Function" || pheno == "Poor Function" {
		return ddi.SeverityMajor
	}
	return ddi.SeverityModerate
}
