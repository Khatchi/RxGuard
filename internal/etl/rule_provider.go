package etl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Khatchi/rxguard/internal/etl/sources"
	"gopkg.in/yaml.v3"
)

// RuleBundle is the vendor-neutral clinical rule payload ingested into a staged dataset snapshot.
// External or commercial rule converters can emit this schema as JSON or YAML and load it via --rule-bundle.
type RuleBundle struct {
	SchemaVersion    string                `yaml:"schema_version" json:"schema_version,omitempty"`
	ProviderName     string                `yaml:"provider_name" json:"provider_name,omitempty"`
	DDIRules         []SeedDDIRule         `yaml:"ddi_rules" json:"ddi_rules,omitempty"`
	DosingRules      []SeedDosingRule      `yaml:"dosing_rules" json:"dosing_rules,omitempty"`
	AllergyRules     []SeedAllergyRule     `yaml:"allergy_rules" json:"allergy_rules,omitempty"`
	PGxRules         []SeedPGxRule         `yaml:"pgx_rules" json:"pgx_rules,omitempty"`
	DuplicationRules []SeedDuplicationRule `yaml:"duplication_rules" json:"duplication_rules,omitempty"`
}

// RulePackLoader is the pluggable adapter boundary for loading clinical rules from local YAML packs,
// open CPIC CSV/TSV tables, or licensed commercial rule providers (e.g., FDB, Medi-Span, DrugBank)
// without modifying the pure-Go CDS domain engines or HTTP handlers.
type RulePackLoader interface {
	Name() string
	Load(ctx context.Context) (*RuleBundle, error)
}

// YAMLRulePackLoader loads clinical rules from explicit YAML files or whole subdirectories
// (ddi/, dosing/, allergy/, pgx/, duplication/) in deterministic sorted filename order.
type YAMLRulePackLoader struct {
	RulesDir             string
	DDIRulesPath         string
	DosingRulesPath      string
	AllergyRulesPath     string
	PGxRulesPath         string
	DuplicationRulesPath string
}

// Name returns the provider label for audit logging.
func (l YAMLRulePackLoader) Name() string {
	return "yaml-clinical-rules"
}

// Load reads and parses all configured YAML rule packs into a single RuleBundle.
func (l YAMLRulePackLoader) Load(_ context.Context) (*RuleBundle, error) {
	bundle := &RuleBundle{ProviderName: l.Name()}

	ddiFiles, err := resolveRuleFiles(l.DDIRulesPath, filepath.Join(l.RulesDir, "ddi"))
	if err != nil {
		return nil, fmt.Errorf("resolve ddi rule files: %w", err)
	}
	for _, path := range ddiFiles {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("read ddi rules %s: %w", path, err)
		}
		var f DDIRuleFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse ddi rules %s: %w", path, err)
		}
		bundle.DDIRules = append(bundle.DDIRules, f.Rules...)
	}

	dosingFiles, err := resolveRuleFiles(l.DosingRulesPath, filepath.Join(l.RulesDir, "dosing"))
	if err != nil {
		return nil, fmt.Errorf("resolve dosing rule files: %w", err)
	}
	for _, path := range dosingFiles {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("read dosing rules %s: %w", path, err)
		}
		var f DosingRuleFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse dosing rules %s: %w", path, err)
		}
		bundle.DosingRules = append(bundle.DosingRules, f.Rules...)
	}

	allergyFiles, err := resolveRuleFiles(l.AllergyRulesPath, filepath.Join(l.RulesDir, "allergy"))
	if err != nil {
		return nil, fmt.Errorf("resolve allergy rule files: %w", err)
	}
	for _, path := range allergyFiles {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("read allergy rules %s: %w", path, err)
		}
		var f AllergyRuleFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse allergy rules %s: %w", path, err)
		}
		bundle.AllergyRules = append(bundle.AllergyRules, f.Rules...)
	}

	pgxFiles, err := resolveRuleFiles(l.PGxRulesPath, filepath.Join(l.RulesDir, "pgx"))
	if err != nil {
		return nil, fmt.Errorf("resolve pgx rule files: %w", err)
	}
	for _, path := range pgxFiles {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("read pgx rules %s: %w", path, err)
		}
		var f PGxRuleFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse pgx rules %s: %w", path, err)
		}
		bundle.PGxRules = append(bundle.PGxRules, f.Rules...)
	}

	dupFiles, err := resolveRuleFiles(l.DuplicationRulesPath, filepath.Join(l.RulesDir, "duplication"))
	if err != nil {
		return nil, fmt.Errorf("resolve duplication rule files: %w", err)
	}
	for _, path := range dupFiles {
		raw, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("read duplication rules %s: %w", path, err)
		}
		var f DuplicationRuleFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse duplication rules %s: %w", path, err)
		}
		bundle.DuplicationRules = append(bundle.DuplicationRules, f.Rules...)
	}

	return bundle, nil
}

// BundleFileRuleLoader loads a single vendor-neutral RuleBundle file in JSON or YAML format,
// allowing external converters (FDB, Medi-Span, DrugBank, hospital formulary) to plug in at runtime
// with zero Go recompilation.
type BundleFileRuleLoader struct {
	Path string
}

// Name returns the provider label for audit logging.
func (l BundleFileRuleLoader) Name() string {
	return "rule-bundle:" + filepath.Base(strings.TrimSpace(l.Path))
}

// Load reads, parses, and validates a JSON or YAML RuleBundle file.
func (l BundleFileRuleLoader) Load(_ context.Context) (*RuleBundle, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(l.Path))
	if cleanPath == "" || cleanPath == "." {
		return &RuleBundle{ProviderName: l.Name()}, nil
	}
	raw, err := os.ReadFile(filepath.Clean(cleanPath))
	if err != nil {
		return nil, fmt.Errorf("read rule bundle %s: %w", cleanPath, err)
	}
	var bundle RuleBundle
	switch strings.ToLower(filepath.Ext(cleanPath)) {
	case ".json":
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return nil, fmt.Errorf("parse json rule bundle %s: %w", cleanPath, err)
		}
	case ".yaml", ".yml":
		if err := yaml.Unmarshal(raw, &bundle); err != nil {
			return nil, fmt.Errorf("parse yaml rule bundle %s: %w", cleanPath, err)
		}
	default:
		return nil, fmt.Errorf("unsupported rule bundle extension %q (expected .json, .yaml, or .yml)", filepath.Ext(cleanPath))
	}
	if bundle.ProviderName == "" {
		bundle.ProviderName = l.Name()
	}
	if err := validateRuleBundle(&bundle); err != nil {
		return nil, fmt.Errorf("invalid rule bundle %s: %w", cleanPath, err)
	}
	return &bundle, nil
}

func validateRuleBundle(b *RuleBundle) error {
	for i, r := range b.DDIRules {
		if strings.TrimSpace(r.RuleID) == "" {
			return fmt.Errorf("ddi_rules[%d] missing rule_id", i)
		}
	}
	for i, r := range b.DosingRules {
		if strings.TrimSpace(r.RuleID) == "" {
			return fmt.Errorf("dosing_rules[%d] missing rule_id", i)
		}
	}
	for i, r := range b.AllergyRules {
		if strings.TrimSpace(r.RuleID) == "" {
			return fmt.Errorf("allergy_rules[%d] missing rule_id", i)
		}
	}
	for i, r := range b.PGxRules {
		if strings.TrimSpace(r.RuleID) == "" {
			return fmt.Errorf("pgx_rules[%d] missing rule_id", i)
		}
	}
	for i, r := range b.DuplicationRules {
		if strings.TrimSpace(r.RuleID) == "" {
			return fmt.Errorf("duplication_rules[%d] missing rule_id", i)
		}
		switch r.Severity {
		case "contraindicated", "major", "moderate", "minor":
		default:
			return fmt.Errorf("duplication_rules[%d] (%s) invalid severity %q", i, r.RuleID, r.Severity)
		}
	}
	return nil
}

// CPICTableRuleLoader adapts an open CPIC CSV/TSV/ZIP table into the pluggable RulePackLoader interface.
type CPICTableRuleLoader struct {
	Path  string
	Limit int
}

// Name returns the provider label for audit logging.
func (l CPICTableRuleLoader) Name() string {
	return "open-cpic-table"
}

// Load streams actionable CPIC Level A/B gene-drug rules from disk.
func (l CPICTableRuleLoader) Load(_ context.Context) (*RuleBundle, error) {
	bundle := &RuleBundle{ProviderName: l.Name()}
	if strings.TrimSpace(l.Path) == "" {
		return bundle, nil
	}
	err := sources.StreamCPICTable(l.Path, l.Limit, func(r sources.CPICGuidelineRow) error {
		cit := map[string]any{
			"source": "CPIC Guideline",
			"title":  fmt.Sprintf("CPIC Guideline for %s and %s", r.Gene, r.DrugName),
		}
		if r.PMID != "" {
			cit["pmid"] = r.PMID
		}
		if r.GuidelineURL != "" {
			cit["url"] = r.GuidelineURL
		} else if r.PMID == "" {
			cit["url"] = "https://cpicpgx.org/guidelines/"
		}
		bundle.PGxRules = append(bundle.PGxRules, SeedPGxRule{
			RuleID:         r.RuleID,
			Gene:           r.Gene,
			Phenotype:      r.Phenotype,
			SubstanceUNII:  r.SubstanceUNII,
			SubstanceName:  r.DrugName,
			CPICLevel:      r.CPICLevel,
			Implications:   r.Implications,
			Recommendation: r.Recommendation,
			Citations:      []map[string]any{cit},
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load cpic table %s: %w", l.Path, err)
	}
	return bundle, nil
}

// CompositeRuleLoader merges multiple RulePackLoaders in order, deduplicating rules by RuleID
// so later loaders (e.g., licensed commercial packs) can cleanly extend or override earlier rules.
type CompositeRuleLoader struct {
	Loaders []RulePackLoader
}

// Name returns the composite provider label.
func (c CompositeRuleLoader) Name() string {
	return "composite-rule-loader"
}

// Load executes all child loaders and returns a deduplicated merged RuleBundle.
func (c CompositeRuleLoader) Load(ctx context.Context) (*RuleBundle, error) {
	merged := &RuleBundle{ProviderName: c.Name()}
	ddiIdx := map[string]int{}
	dosingIdx := map[string]int{}
	allergyIdx := map[string]int{}
	pgxIdx := map[string]int{}
	dupIdx := map[string]int{}

	for _, loader := range c.Loaders {
		if loader == nil {
			continue
		}
		b, err := loader.Load(ctx)
		if err != nil {
			return nil, fmt.Errorf("rule loader %s: %w", loader.Name(), err)
		}
		if b == nil {
			continue
		}
		for _, r := range b.DDIRules {
			if i, exists := ddiIdx[r.RuleID]; exists {
				merged.DDIRules[i] = r
				continue
			}
			ddiIdx[r.RuleID] = len(merged.DDIRules)
			merged.DDIRules = append(merged.DDIRules, r)
		}
		for _, r := range b.DosingRules {
			if i, exists := dosingIdx[r.RuleID]; exists {
				merged.DosingRules[i] = r
				continue
			}
			dosingIdx[r.RuleID] = len(merged.DosingRules)
			merged.DosingRules = append(merged.DosingRules, r)
		}
		for _, r := range b.AllergyRules {
			if i, exists := allergyIdx[r.RuleID]; exists {
				merged.AllergyRules[i] = r
				continue
			}
			allergyIdx[r.RuleID] = len(merged.AllergyRules)
			merged.AllergyRules = append(merged.AllergyRules, r)
		}
		for _, r := range b.PGxRules {
			if i, exists := pgxIdx[r.RuleID]; exists {
				merged.PGxRules[i] = r
				continue
			}
			pgxIdx[r.RuleID] = len(merged.PGxRules)
			merged.PGxRules = append(merged.PGxRules, r)
		}
		for _, r := range b.DuplicationRules {
			if i, exists := dupIdx[r.RuleID]; exists {
				merged.DuplicationRules[i] = r
				continue
			}
			dupIdx[r.RuleID] = len(merged.DuplicationRules)
			merged.DuplicationRules = append(merged.DuplicationRules, r)
		}
	}
	return merged, nil
}

// resolveRuleFiles collects YAML files from an explicit file/directory path, falling back to fallbackDir.
func resolveRuleFiles(explicitPath, fallbackDir string) ([]string, error) {
	target := strings.TrimSpace(explicitPath)
	if target == "" {
		target = strings.TrimSpace(fallbackDir)
	}
	if target == "" {
		return nil, nil
	}

	// Support comma-separated explicit paths (e.g., "a.yaml,b.yaml").
	if strings.Contains(target, ",") {
		parts := strings.Split(target, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if clean := strings.TrimSpace(p); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}

	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) && explicitPath == "" {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return []string{target}, nil
	}

	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		lower := strings.ToLower(e.Name())
		if strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
			out = append(out, filepath.Join(target, e.Name()))
		}
	}
	slices.Sort(out)
	return out, nil
}
