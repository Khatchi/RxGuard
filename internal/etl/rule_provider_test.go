package etl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type stubRuleLoader struct {
	name   string
	bundle *RuleBundle
}

// Name returns the stub loader name.
func (s stubRuleLoader) Name() string { return s.name }

// Load returns the preconfigured stub RuleBundle.
func (s stubRuleLoader) Load(_ context.Context) (*RuleBundle, error) { return s.bundle, nil }

// TestCompositeRuleLoader_DeduplicatesAndOverridesByRuleID verifies vendor override semantics.
func TestCompositeRuleLoader_DeduplicatesAndOverridesByRuleID(t *testing.T) {
	base := stubRuleLoader{
		name: "open-rules",
		bundle: &RuleBundle{
			DDIRules: []SeedDDIRule{
				{RuleID: "DDI-1", Severity: "moderate"},
				{RuleID: "DDI-2", Severity: "major"},
			},
			PGxRules: []SeedPGxRule{
				{RuleID: "PGX-1", Gene: "CYP2C19", Recommendation: "Open guidance"},
			},
		},
	}
	commercial := stubRuleLoader{
		name: "commercial-override",
		bundle: &RuleBundle{
			DDIRules: []SeedDDIRule{
				{RuleID: "DDI-1", Severity: "contraindicated"},
				{RuleID: "DDI-3", Severity: "major"},
			},
			PGxRules: []SeedPGxRule{
				{RuleID: "PGX-1", Gene: "CYP2C19", Recommendation: "Commercial guidance"},
			},
		},
	}

	merged, err := (CompositeRuleLoader{Loaders: []RulePackLoader{base, commercial}}).Load(context.Background())
	if err != nil {
		t.Fatalf("CompositeRuleLoader.Load error: %v", err)
	}
	if len(merged.DDIRules) != 3 || merged.DDIRules[0].Severity != "contraindicated" {
		t.Fatalf("expected 3 deduplicated DDI rules with DDI-1 overridden, got %+v", merged.DDIRules)
	}
	if len(merged.PGxRules) != 1 || merged.PGxRules[0].Recommendation != "Commercial guidance" {
		t.Fatalf("expected PGX-1 overridden by commercial loader, got %+v", merged.PGxRules)
	}
}

// TestCPICTableRuleLoader verifies streaming an open CPIC CSV into SeedPGxRule entries.
func TestCPICTableRuleLoader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cpic.csv")
	body := "Gene,Drug,Phenotype,CPIC Level,UNII,Implications,Recommendation,PMID\n" +
		"SLCO1B1,Atorvastatin,Poor Function,A,48A5M73Z4Q,Increased myopathy risk.,Limit dose to <=20 mg or switch statin.,35152405\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	b, err := (CPICTableRuleLoader{Path: p}).Load(context.Background())
	if err != nil {
		t.Fatalf("CPICTableRuleLoader.Load error: %v", err)
	}
	if len(b.PGxRules) != 1 || b.PGxRules[0].SubstanceUNII != "48A5M73Z4Q" || b.PGxRules[0].SubstanceName != "Atorvastatin" {
		t.Fatalf("unexpected CPIC bundle: %+v", b.PGxRules)
	}
}
