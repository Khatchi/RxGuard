package sources

import (
	"archive/zip"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CPICGuidelineRow represents a single actionable CPIC gene-drug recommendation row
// parsed from an open CPIC CSV/TSV table or FDA pharmacogenetic guidance export.
type CPICGuidelineRow struct {
	RuleID         string
	Gene           string
	Phenotype      string
	DrugName       string
	SubstanceUNII  string
	CPICLevel      string
	Implications   string
	Recommendation string
	PMID           string
	GuidelineURL   string
}

// StreamCPICTable streams actionable CPIC Level A/B rows from a .csv, .tsv, or .zip archive.
func StreamCPICTable(path string, limit int, fn func(CPICGuidelineRow) error) error {
	clean := filepath.Clean(path)
	if strings.HasSuffix(strings.ToLower(clean), ".zip") {
		zr, err := zip.OpenReader(clean)
		if err != nil {
			return fmt.Errorf("open cpic zip %s: %w", clean, err)
		}
		defer func() { _ = zr.Close() }()

		for _, f := range zr.File {
			lower := strings.ToLower(f.Name)
			if strings.HasSuffix(lower, ".csv") || strings.HasSuffix(lower, ".tsv") {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				comma := ','
				if strings.HasSuffix(lower, ".tsv") {
					comma = '\t'
				}
				err = StreamCPICTableReader(rc, comma, limit, fn)
				_ = rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .csv or .tsv entry found inside %s", clean)
	}

	f, err := os.Open(clean)
	if err != nil {
		return fmt.Errorf("open cpic file %s: %w", clean, err)
	}
	defer func() { _ = f.Close() }()

	comma := ','
	if strings.HasSuffix(strings.ToLower(clean), ".tsv") {
		comma = '\t'
	}
	return StreamCPICTableReader(f, comma, limit, fn)
}

// StreamCPICTableReader parses header-driven CPIC CSV/TSV rows and filters to actionable Level A/B guidance.
func StreamCPICTableReader(r io.Reader, comma rune, limit int, fn func(CPICGuidelineRow) error) error {
	cr := csv.NewReader(r)
	cr.Comma = comma
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	header, err := cr.Read()
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read cpic header: %w", err)
	}

	cols := make(map[string]int, len(header))
	for i, h := range header {
		norm := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		cols[norm] = i
	}

	geneCol := firstExistingCol(cols, "GENE", "GENE SYMBOL", "GENES")
	drugCol := firstExistingCol(cols, "DRUG", "DRUG NAME", "SUBSTANCE", "SUBSTANCE_NAME")
	phenoCol := firstExistingCol(cols, "PHENOTYPE", "METABOLIZER STATUS", "PHENOTYPE_LABEL")
	recCol := firstExistingCol(cols, "RECOMMENDATION", "DRUG RECOMMENDATION", "GUIDANCE")
	if geneCol < 0 || drugCol < 0 || phenoCol < 0 || recCol < 0 {
		return fmt.Errorf("cpic table header missing required columns (gene, drug, phenotype, recommendation)")
	}

	levelCol := firstExistingCol(cols, "CPIC LEVEL", "CPIC_LEVEL", "LEVEL")
	impCol := firstExistingCol(cols, "IMPLICATIONS", "CLINICAL IMPLICATIONS")
	uniiCol := firstExistingCol(cols, "UNII", "SUBSTANCE_UNII")
	pmidCol := firstExistingCol(cols, "PMID", "PUBMED_ID")
	urlCol := firstExistingCol(cols, "GUIDELINE URL", "GUIDELINE_URL", "URL")
	idCol := firstExistingCol(cols, "RULE_ID", "ID")

	count := 0
	for {
		if limit > 0 && count >= limit {
			return nil
		}
		row, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read cpic row #%d: %w", count+1, err)
		}

		gene := strings.ToUpper(colVal(row, geneCol))
		drug := colVal(row, drugCol)
		pheno := colVal(row, phenoCol)
		rec := colVal(row, recCol)
		if gene == "" || drug == "" || pheno == "" || rec == "" {
			continue
		}

		level := normalizeCPICLevel(colVal(row, levelCol))
		if level != "A" && level != "B" {
			// Only ingest actionable CPIC Level A/B evidence rules.
			continue
		}

		ruleID := colVal(row, idCol)
		if ruleID == "" {
			ruleID = buildCPICRuleID(gene, drug, pheno)
		}
		implications := colVal(row, impCol)
		if implications == "" {
			implications = fmt.Sprintf("CPIC Level %s pharmacogenomic interaction for %s (%s) with %s.", level, gene, pheno, drug)
		}

		out := CPICGuidelineRow{
			RuleID:         ruleID,
			Gene:           gene,
			Phenotype:      pheno,
			DrugName:       drug,
			SubstanceUNII:  strings.ToUpper(colVal(row, uniiCol)),
			CPICLevel:      level,
			Implications:   implications,
			Recommendation: rec,
			PMID:           colVal(row, pmidCol),
			GuidelineURL:   colVal(row, urlCol),
		}
		if err := fn(out); err != nil {
			return err
		}
		count++
	}
}

// normalizeCPICLevel extracts the primary CPIC letter grade (A, B, C, D) from values like "A", "A/B", or "B".
func normalizeCPICLevel(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "A"
	}
	switch s[0] {
	case 'A':
		return "A"
	case 'B':
		return "B"
	case 'C':
		return "C"
	case 'D':
		return "D"
	default:
		return ""
	}
}

// buildCPICRuleID synthesizes a deterministic uppercase rule identifier from gene, drug, and phenotype.
func buildCPICRuleID(gene, drug, phenotype string) string {
	clean := func(s string) string {
		r := strings.NewReplacer(" ", "_", "-", "_", "*", "_", "/", "_", "(", "", ")", "")
		return strings.ToUpper(r.Replace(strings.TrimSpace(s)))
	}
	return fmt.Sprintf("PGX-CPIC-%s-%s-%s", clean(gene), clean(drug), clean(phenotype))
}
