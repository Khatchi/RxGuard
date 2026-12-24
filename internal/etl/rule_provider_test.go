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

// TestBundleFileRuleLoader_JSONAndYAML verifies vendor-neutral runtime RuleBundle loading and override semantics.
func TestBundleFileRuleLoader_JSONAndYAML(t *testing.T) {
	dir := t.TempDir()

	jsonPath := filepath.Join(dir, "vendor.json")
	jsonBody := `{
		"schema_version": "1.0",
		"provider_name": "acme-commercial-cds",
		"ddi_rules": [{"rule_id": "DDI-1", "rule_kind": "pair", "severity": "contraindicated"}],
		"duplication_rules": [{
			"rule_id": "DUP-CLASS-CUSTOM",
			"class_label": "Custom Commercial Class",
			"severity": "major",
			"max_allowed": 1,
			"match_spec": {"inn_list": ["ibuprofen", "naproxen"]},
			"clinical_rationale": "Custom rationale",
			"management": "Custom management"
		}]
	}`
	if err := os.WriteFile(jsonPath, []byte(jsonBody), 0o600); err != nil {
		t.Fatal(err)
	}

	b, err := (BundleFileRuleLoader{Path: jsonPath}).Load(context.Background())
	if err != nil {
		t.Fatalf("BundleFileRuleLoader(JSON) error: %v", err)
	}
	if b.ProviderName != "acme-commercial-cds" || len(b.DDIRules) != 1 || len(b.DuplicationRules) != 1 {
		t.Fatalf("unexpected JSON bundle: %+v", b)
	}

	// Verify invalid severity fails fast.
	badPath := filepath.Join(dir, "bad.yaml")
	badBody := "duplication_rules:\n  - rule_id: DUP-BAD\n    severity: critical_typo\n"
	if err := os.WriteFile(badPath, []byte(badBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (BundleFileRuleLoader{Path: badPath}).Load(context.Background()); err == nil {
		t.Fatal("expected validation error for invalid duplication severity")
	}

	// Verify CompositeRuleLoader overrides duplication rules by RuleID.
	yamlOverride := filepath.Join(dir, "override.yaml")
	overrideBody := "duplication_rules:\n  - rule_id: DUP-CLASS-CUSTOM\n    class_label: Overridden\n    severity: contraindicated\n"
	if err := os.WriteFile(yamlOverride, []byte(overrideBody), 0o600); err != nil {
		t.Fatal(err)
	}
	merged, err := (CompositeRuleLoader{Loaders: []RulePackLoader{
		BundleFileRuleLoader{Path: jsonPath},
		BundleFileRuleLoader{Path: yamlOverride},
	}}).Load(context.Background())
	if err != nil {
		t.Fatalf("CompositeRuleLoader error: %v", err)
	}
	if len(merged.DuplicationRules) != 1 || merged.DuplicationRules[0].Severity != "contraindicated" {
		t.Fatalf("expected DUP-CLASS-CUSTOM overridden to contraindicated, got %+v", merged.DuplicationRules)
	}
}
