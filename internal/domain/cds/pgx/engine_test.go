package pgx

import (
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

func sampleCPICRules() []Rule {
	return []Rule{
		{
			RuleID:         "PGX-CYP2C19-CLOPIDOGREL-PM",
			Gene:           "CYP2C19",
			Phenotype:      "Poor Metabolizer",
			SubstanceUNII:  "A74586SNO7",
			SubstanceName:  "Clopidogrel",
			CPICLevel:      "A",
			Implications:   "Loss of active thiol metabolite formation.",
			Recommendation: "Avoid clopidogrel for ACS/PCI; use prasugrel or ticagrelor.",
		},
		{
			RuleID:         "PGX-SLCO1B1-SIMVASTATIN-DF",
			Gene:           "SLCO1B1",
			Phenotype:      "Decreased Function",
			SubstanceUNII:  "AGG2FN16EV",
			SubstanceName:  "Simvastatin",
			CPICLevel:      "A",
			Implications:   "Elevated myopathy risk.",
			Recommendation: "Prescribe an alternative statin or limit simvastatin <= 20 mg/day.",
		},
		{
			RuleID:         "PGX-CYP2C19-OMEPRAZOLE-UM",
			Gene:           "CYP2C19",
			Phenotype:      "Ultrarapid Metabolizer",
			SubstanceUNII:  "KG60484QX9",
			SubstanceName:  "Omeprazole",
			CPICLevel:      "A",
			Implications:   "Reduced exposure; treatment failure risk.",
			Recommendation: "Increase starting dose by 100% or use rabeprazole.",
		},
	}
}

func TestEvaluate_CYP2C19ShorthandPM_ClopidogrelContraindicated(t *testing.T) {
	meds := []MedicationContext{
		{DisplayName: "Clopidogrel 75 mg Oral Tablet", SubstanceUNIIs: []string{"A74586SNO7"}},
	}
	res := Evaluate(meds, []GenotypeInput{{Gene: "cyp2c19", Phenotype: "PM"}}, sampleCPICRules(), nil)
	if res.HighestSeverity != ddi.SeverityContraindicated || res.TotalFound != 1 {
		t.Fatalf("expected 1 contraindicated alert for CYP2C19 PM + Clopidogrel, got %+v", res)
	}
}

func TestEvaluate_SLCO1B1_DecreasedFunction_And_CYP2C19_UM_Sorted(t *testing.T) {
	meds := []MedicationContext{
		{DisplayName: "Simvastatin 40 mg", SubstanceUNIIs: []string{"AGG2FN16EV"}},
		{DisplayName: "Omeprazole 20 mg", SubstanceUNIIs: []string{"KG60484QX9"}},
	}
	genotypes := []GenotypeInput{
		{Gene: "CYP2C19", Phenotype: "UM"},
		{Gene: "SLCO1B1", Phenotype: "DF"},
	}
	res := Evaluate(meds, genotypes, sampleCPICRules(), nil)
	if res.TotalFound != 2 || res.HighestSeverity != ddi.SeverityMajor {
		t.Fatalf("expected 2 alerts with highest=major, got %+v", res)
	}
	if res.Alerts[0].Severity != ddi.SeverityMajor || res.Alerts[1].Severity != ddi.SeverityModerate {
		t.Fatalf("expected major sorted before moderate, got %+v", res.Alerts)
	}
}

func TestEvaluate_NormalMetabolizer_ReturnsNone(t *testing.T) {
	meds := []MedicationContext{
		{DisplayName: "Clopidogrel 75 mg", SubstanceUNIIs: []string{"A74586SNO7"}},
	}
	res := Evaluate(meds, []GenotypeInput{{Gene: "CYP2C19", Phenotype: "NM"}}, sampleCPICRules(), nil)
	if res.TotalFound != 0 || res.HighestSeverity != ddi.SeverityNone {
		t.Fatalf("expected clean none result for Normal Metabolizer, got %+v", res)
	}
}
