package sources

import (
	"strings"
	"testing"
)

// TestStreamCPICTableReader verifies CPIC CSV parsing, Level A/B filtering, and rule ID generation.
func TestStreamCPICTableReader(t *testing.T) {
	csvData := strings.Join([]string{
		"Gene,Drug,Phenotype,CPIC Level,UNII,Implications,Recommendation,PMID",
		"CYP2D6,Codeine,Ultrarapid Metabolizer,A,UX6OWY2V7J,Increased morphine formation.,Avoid codeine use due to potential for toxicity.,33387367",
		"SLCO1B1,Atorvastatin,Poor Function,A/B,48A5M73Z4Q,Increased atorvastatin exposure.,Prescribe <=20 mg or alternative statin.,35152405",
		"CYP2C19,Citalopram,Poor Metabolizer,C,,Lower evidence tier.,Informational only.,",
	}, "\n")

	var out []CPICGuidelineRow
	if err := StreamCPICTableReader(strings.NewReader(csvData), ',', 0, func(r CPICGuidelineRow) error {
		out = append(out, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamCPICTableReader error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 Level A/B rows (skipping Level C), got %d: %+v", len(out), out)
	}
	if out[0].Gene != "CYP2D6" || out[0].RuleID != "PGX-CPIC-CYP2D6-CODEINE-ULTRARAPID_METABOLIZER" || out[0].PMID != "33387367" {
		t.Fatalf("unexpected first CPIC row: %+v", out[0])
	}
	if out[1].CPICLevel != "A" || out[1].SubstanceUNII != "48A5M73Z4Q" {
		t.Fatalf("unexpected second CPIC row: %+v", out[1])
	}
}
