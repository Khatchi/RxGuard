package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/pkg/rxguard"
	"github.com/shopspring/decimal"
)

// version is stamped at build time via -ldflags="-X main.version=<tag>".
var version = "dev"

// exitCodeError carries a non-zero exit status (e.g. exit code 2 on CI --fail-on breach).
type exitCodeError struct {
	code int
	msg  string
}

func (e *exitCodeError) Error() string { return e.msg }

// multiFlag collects repeatable CLI flags such as --med, --allergy, --gene, or --code.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		*m = append(*m, trimmed)
	}
	return nil
}

func main() {
	code := run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage(stdout)
		return 0
	}

	var err error
	switch args[0] {
	case "version":
		fprintln(stdout, version)
		return 0
	case "config":
		err = cmdConfig(args[1:], stdout)
	case "status":
		err = cmdStatus(ctx, args[1:], stdout)
	case "search":
		err = cmdSearch(ctx, args[1:], stdout)
	case "drug":
		err = cmdDrug(ctx, args[1:], stdout)
	case "substance":
		err = cmdSubstance(ctx, args[1:], stdout)
	case "codes":
		err = cmdCodes(ctx, args[1:], stdin, stdout)
	case "metrics":
		err = cmdMetrics(ctx, args[1:], stdout)
	case "check":
		err = cmdCheck(ctx, args[1:], stdout)
	case "review":
		err = cmdReview(ctx, args[1:], stdout)
	default:
		fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 1
	}

	if err != nil {
		var ec *exitCodeError
		if errors.As(err, &ec) {
			if ec.msg != "" {
				fprintln(stderr, ec.msg)
			}
			return ec.code
		}
		fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fprintln(w, `rxguard — CLI client for the RxGuard Drug Knowledge & Clinical Decision Support API

Usage:
  rxguard <command> [flags]

Commands:
  config    Manage saved API URL & API key (~/.config/rxguard/config.json)
  status    Check /healthz, /readyz, and active dataset version
  search    Fuzzy search canonical clinical drugs (GET /v1/drugs/search)
  drug      Inspect a drug by RxCUI or UUID, its products, or FHIR R4 projection
  substance Inspect an active moiety or salt substance by UUID
  codes     Batch-resolve NDC/RxCUI/DIN/SNOMED/UNII codes (--code or CSV --file)
  metrics   Calculate IBW, AdjBW, BSA, CrCl & CKD-EPI 2021 (offline by default)
  check     Run a standalone CDS engine (interactions|dosing|allergies|pgx|duplications)
  review    Run unified 6-engine Medication Regimen Review (supports CI --fail-on)
  version   Print CLI build version`)
}

func newClientFromFlags(flagURL, flagKey string) (*rxguard.Client, error) {
	baseURL, apiKey := resolveConnection(flagURL, flagKey)
	return rxguard.NewClient(baseURL, apiKey, rxguard.WithUserAgent("rxguard-cli/"+version))
}

func cmdConfig(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: rxguard config <set|show> [flags]")
	}
	cfgPath, err := defaultConfigPath()
	if err != nil {
		return err
	}

	switch args[0] {
	case "show":
		cfg, err := loadConfig(cfgPath)
		if err != nil {
			return err
		}
		fprintf(stdout, "Config File: %s\n", cfgPath)
		fprintf(stdout, "Base URL:    %s\n", cfg.BaseURL)
		fprintf(stdout, "API Key:     %s\n", maskKey(cfg.APIKey))
		return nil

	case "set":
		fs := flag.NewFlagSet("config set", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		urlFlag := fs.String("url", "", "default RxGuard API base URL")
		keyFlag := fs.String("api-key", "", "default RxGuard API key")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := loadConfig(cfgPath)
		if err != nil {
			return err
		}
		if u := strings.TrimSpace(*urlFlag); u != "" {
			cfg.BaseURL = strings.TrimRight(u, "/")
		}
		if k := strings.TrimSpace(*keyFlag); k != "" {
			cfg.APIKey = k
		}
		if err := saveConfig(cfgPath, cfg); err != nil {
			return err
		}
		fprintf(stdout, "Saved configuration to %s (url=%s, api_key=%s)\n", cfgPath, cfg.BaseURL, maskKey(cfg.APIKey))
		return nil

	default:
		return fmt.Errorf("unknown config subcommand %q (expected set or show)", args[0])
	}
}

func cmdStatus(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	health, err := client.Health(reqCtx)
	if err != nil {
		return err
	}
	ready, readyErr := client.Ready(reqCtx)
	ds, dsErr := client.CurrentDataset(reqCtx)

	if *asJSON {
		out := map[string]any{"health": health}
		if ready != nil {
			out["ready"] = ready
		}
		if ds != nil {
			out["dataset"] = ds
		}
		if dsErr != nil {
			out["dataset_error"] = dsErr.Error()
		}
		return printJSON(stdout, out)
	}

	fprintf(stdout, "Service:  %s (%s, version=%s)\n", health.Service, health.Status, dashIfEmpty(health.Version))
	if readyErr == nil && ready != nil {
		fprintf(stdout, "Ready:    %s\n", ready.Status)
	} else if readyErr != nil {
		fprintf(stdout, "Ready:    error (%v)\n", readyErr)
	}
	if dsErr == nil && ds != nil {
		fprintf(stdout, "Dataset:  %s (%s)\n", ds.VersionID, ds.Status)
		if ds.PublishedAt != nil {
			fprintf(stdout, "Published: %s\n", ds.PublishedAt.UTC().Format(time.RFC3339))
		}
	} else if dsErr != nil {
		fprintf(stdout, "Dataset:  unavailable (%v)\n", dsErr)
	}
	return nil
}

func cmdSearch(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	country := fs.String("country", "", "2-letter country filter (US, CA, GB, EU)")
	route := fs.String("route", "", "route filter (ORAL, INTRAVENOUS, TOPICAL)")
	atc := fs.String("atc", "", "WHO ATC prefix filter (e.g. C10AA)")
	limit := fs.Int("limit", 20, "max results (1-100)")
	offset := fs.Int("offset", 0, "pagination offset")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}
	res, err := client.SearchDrugs(ctx, rxguard.SearchOptions{
		Query:       query,
		CountryCode: *country,
		Route:       *route,
		ATCPrefix:   *atc,
		Limit:       *limit,
		Offset:      *offset,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(stdout, res)
	}
	printSearchTable(stdout, res)
	return nil
}

func cmdDrug(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "products" {
		return cmdDrugProducts(ctx, args[1:], stdout)
	}

	fs := flag.NewFlagSet("drug", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	includeProducts := fs.Bool("products", false, "include marketed products and packages")
	includeMonograph := fs.Bool("monograph", false, "include FDA SPL monograph sections")
	country := fs.String("country", "", "2-letter country filter")
	productsLimit := fs.Int("products-limit", 25, "max products to embed")
	asFHIR := fs.Bool("fhir", false, "fetch HL7 FHIR R4 MedicationKnowledge projection")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: rxguard drug <rxcui-or-uuid> [flags]  OR  rxguard drug products <uuid> [flags]")
	}

	target := strings.TrimSpace(fs.Arg(0))
	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}

	if *asFHIR {
		id := target
		if !looksLikeUUID(target) {
			d, err := client.GetDrugByRxCUI(ctx, target, rxguard.DrugLookupOptions{})
			if err != nil {
				return err
			}
			id = d.ClinicalDrugID
		}
		raw, err := client.GetFHIRMedicationKnowledge(ctx, id, *country)
		if err != nil {
			return err
		}
		return printJSON(stdout, raw)
	}

	opts := rxguard.DrugLookupOptions{
		IncludeIngredients: true,
		IncludeProducts:    *includeProducts,
		IncludeMonograph:   *includeMonograph,
		CountryCode:        *country,
		ProductsLimit:      *productsLimit,
	}

	var detail *rxguard.DrugDetail
	if looksLikeUUID(target) {
		detail, err = client.GetDrug(ctx, target, opts)
	} else {
		detail, err = client.GetDrugByRxCUI(ctx, target, opts)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(stdout, detail)
	}
	printDrugDetail(stdout, detail)
	return nil
}

func cmdDrugProducts(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("drug products", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	country := fs.String("country", "", "2-letter country filter")
	monograph := fs.Bool("monograph", false, "include SPL monograph sections")
	limit := fs.Int("limit", 25, "page size (1-100)")
	offset := fs.Int("offset", 0, "pagination offset")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: rxguard drug products <clinical-drug-uuid> [flags]")
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}
	page, err := client.ListDrugProducts(ctx, fs.Arg(0), rxguard.ProductsOptions{
		CountryCode:      *country,
		IncludeMonograph: *monograph,
		Limit:            *limit,
		Offset:           *offset,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(stdout, page)
	}
	fprintf(stdout, "Dataset: %s  (total=%d, showing %d from offset %d)\n\n", page.DatasetVersion, page.Total, page.Count, page.Offset)
	printProductsTable(stdout, page.Items)
	return nil
}

func cmdSubstance(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("substance", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: rxguard substance <substance-uuid> [flags]")
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}
	sub, err := client.GetSubstance(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(stdout, sub)
	}
	printSubstanceDetail(stdout, sub)
	return nil
}

func cmdCodes(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "resolve" {
		return errors.New("usage: rxguard codes resolve [--code SYSTEM:CODE ...] [--file codes.csv|-]")
	}
	fs := flag.NewFlagSet("codes resolve", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	var codeSpecs multiFlag
	fs.Var(&codeSpecs, "code", "code to resolve as SYSTEM:CODE (repeatable)")
	filePath := fs.String("file", "", "CSV file (system,code) or '-' for stdin")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	var inputs []rxguard.CodeInput
	for _, spec := range codeSpecs {
		ci, err := parseCodeSpec(spec)
		if err != nil {
			return err
		}
		inputs = append(inputs, ci)
	}
	if *filePath != "" {
		fileInputs, err := readCodesFromFile(*filePath, stdin)
		if err != nil {
			return err
		}
		inputs = append(inputs, fileInputs...)
	}
	if len(inputs) == 0 {
		return errors.New("provide at least one --code SYSTEM:CODE or --file <path.csv|->")
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}

	// Chunk at 100 codes per request to match server limits cleanly on large CSV batches.
	merged := &rxguard.ResolveResult{
		Resolved: []rxguard.ResolvedCode{},
		Unmapped: []rxguard.UnmappedInput{},
	}
	for start := 0; start < len(inputs); start += 100 {
		end := min(start+100, len(inputs))
		chunkRes, err := client.ResolveCodes(ctx, inputs[start:end])
		if err != nil {
			return err
		}
		merged.DatasetVersion = chunkRes.DatasetVersion
		merged.Resolved = append(merged.Resolved, chunkRes.Resolved...)
		merged.Unmapped = append(merged.Unmapped, chunkRes.Unmapped...)
	}

	if *asJSON {
		return printJSON(stdout, merged)
	}
	printResolveResult(stdout, merged)
	return nil
}

func cmdMetrics(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("metrics", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL (used with --online)")
	flagKey := fs.String("api-key", "", "RxGuard API key (used with --online)")
	age := fs.Int("age", 0, "patient age in years (18-120)")
	sex := fs.String("sex", "", "patient sex (male|female)")
	weight := fs.String("weight", "", "patient weight in kg")
	height := fs.String("height", "", "patient height in cm")
	scr := fs.String("scr", "", "optional serum creatinine in mg/dL")
	online := fs.Bool("online", false, "call POST /v1/cds/metrics/calculate instead of local offline engine")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *online {
		client, err := newClientFromFlags(*flagURL, *flagKey)
		if err != nil {
			return err
		}
		res, err := client.CalculateMetrics(ctx, rxguard.PatientInput{
			AgeYears:           *age,
			Sex:                *sex,
			WeightKg:           *weight,
			HeightCm:           *height,
			SerumCreatinineMgD: *scr,
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(stdout, res)
		}
		printPatientMetrics(stdout, res.PatientMetrics, "online API")
		return nil
	}

	// Offline pure-Go calculation (zero server or API key required).
	wDec, err := decimal.NewFromString(strings.TrimSpace(*weight))
	if err != nil {
		return fmt.Errorf("invalid --weight %q: %w", *weight, err)
	}
	hDec, err := decimal.NewFromString(strings.TrimSpace(*height))
	if err != nil {
		return fmt.Errorf("invalid --height %q: %w", *height, err)
	}
	var scrDec decimal.Decimal
	if s := strings.TrimSpace(*scr); s != "" {
		scrDec, err = decimal.NewFromString(s)
		if err != nil {
			return fmt.Errorf("invalid --scr %q: %w", *scr, err)
		}
	}

	pm, err := metrics.Calculate(metrics.PatientInput{
		AgeYears:           *age,
		Sex:                metrics.Sex(*sex),
		WeightKg:           wDec,
		HeightCm:           hDec,
		SerumCreatinineMgD: scrDec,
	})
	if err != nil {
		return err
	}

	wire := &rxguard.PatientMetrics{
		ABWKg:    pm.ABWKg.String(),
		IBWKg:    pm.IBWKg.String(),
		AdjBWKg:  pm.AdjBWKg.String(),
		BSAM2:    pm.BSAM2.String(),
		Warnings: pm.Warnings,
	}
	if pm.CrCl != nil {
		wire.CrCl = &rxguard.CalculatedMetric{Value: pm.CrCl.Value.String(), Unit: pm.CrCl.Unit, Formula: pm.CrCl.Formula}
	}
	if pm.EGFR != nil {
		wire.EGFR = &rxguard.CalculatedMetric{Value: pm.EGFR.Value.String(), Unit: pm.EGFR.Unit, Formula: pm.EGFR.Formula}
	}
	if *asJSON {
		return printJSON(stdout, map[string]any{"patient_metrics": wire, "mode": "offline"})
	}
	printPatientMetrics(stdout, wire, "offline")
	return nil
}

func cmdCheck(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: rxguard check <interactions|dosing|allergies|pgx|duplications> [flags]")
	}
	engine := strings.ToLower(strings.TrimSpace(args[0]))

	fs := flag.NewFlagSet("check "+engine, flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	var medSpecs, allergySpecs, geneSpecs multiFlag
	fs.Var(&medSpecs, "med", "medication as SYSTEM:CODE or SYSTEM:CODE@VALUE:UCUM:FREQ (repeatable)")
	fs.Var(&allergySpecs, "allergy", "allergy as SYSTEM:CODE[:REACTION_TYPE] (repeatable)")
	fs.Var(&geneSpecs, "gene", "genotype as GENE:PHENOTYPE (repeatable)")
	minRisk := fs.String("min-risk", "", "minimum allergy risk_level (negligible|low|moderate|high)")
	age := fs.Int("age", 0, "patient age in years")
	sex := fs.String("sex", "", "patient sex (male|female)")
	weight := fs.String("weight", "", "patient weight in kg")
	height := fs.String("height", "", "patient height in cm")
	scr := fs.String("scr", "", "patient serum creatinine in mg/dL")
	failOn := fs.String("fail-on", "", "exit code 2 if highest_severity >= threshold (minor|moderate|major|contraindicated)")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	meds, err := parseMedSpecs(medSpecs)
	if err != nil {
		return err
	}
	if len(meds) == 0 {
		return errors.New("provide at least one --med SYSTEM:CODE")
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}

	var highest string
	switch engine {
	case "interactions":
		codes := make([]rxguard.CodeInput, 0, len(meds))
		for _, m := range meds {
			codes = append(codes, rxguard.CodeInput{System: m.System, Code: m.Code})
		}
		res, err := client.CheckInteractions(ctx, codes)
		if err != nil {
			return err
		}
		highest = res.HighestSeverity
		if *asJSON {
			if err := printJSON(stdout, res); err != nil {
				return err
			}
		} else {
			fprintf(stdout, "Highest Severity: %s (interactions=%d)\n", strings.ToUpper(res.HighestSeverity), res.TotalFound)
			printCoverageBanner(stdout, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
			for _, a := range res.Alerts {
				fprintf(stdout, "  [%s] %s (%s): %s\n", strings.ToUpper(a.Severity), a.RuleID, strings.Join(a.InvolvedDrugs, " + "), a.Management)
			}
		}

	case "dosing":
		res, err := client.EvaluateDosing(ctx, rxguard.DosingEvaluateRequest{
			Medications: meds,
			Patient:     buildOptionalPatient(*age, *sex, *weight, *height, *scr),
		})
		if err != nil {
			return err
		}
		highest = res.HighestSeverity
		if *asJSON {
			if err := printJSON(stdout, res); err != nil {
				return err
			}
		} else {
			fprintf(stdout, "Highest Severity: %s (dosing_alerts=%d)\n", strings.ToUpper(res.HighestSeverity), res.TotalFound)
			printCoverageBanner(stdout, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
			for _, a := range res.Alerts {
				fprintf(stdout, "  [%s] %s (%s — %s): %s\n", strings.ToUpper(a.Severity), a.RuleID, a.DrugName, a.Category, a.Guidance)
			}
		}

	case "allergies":
		als, err := parseAllergySpecs(allergySpecs)
		if err != nil {
			return err
		}
		res, err := client.CheckAllergies(ctx, rxguard.AllergyCheckRequest{
			Medications:  meds,
			Allergies:    als,
			MinRiskLevel: *minRisk,
		})
		if err != nil {
			return err
		}
		highest = res.HighestSeverity
		if *asJSON {
			if err := printJSON(stdout, res); err != nil {
				return err
			}
		} else {
			fprintf(stdout, "Highest Severity: %s (allergy_alerts=%d)\n", strings.ToUpper(res.HighestSeverity), res.TotalFound)
			printCoverageBanner(stdout, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
			for _, a := range res.Alerts {
				fprintf(stdout, "  [%s / risk=%s] %s (%s -> %s): %s\n", strings.ToUpper(a.Severity), a.RiskLevel, a.RuleID, a.AllergenName, a.DrugName, a.Guidance)
			}
		}

	case "pgx":
		genes, err := parseGeneSpecs(geneSpecs)
		if err != nil {
			return err
		}
		res, err := client.CheckPGx(ctx, rxguard.PGxCheckRequest{
			Medications: meds,
			Genotypes:   genes,
		})
		if err != nil {
			return err
		}
		highest = res.HighestSeverity
		if *asJSON {
			if err := printJSON(stdout, res); err != nil {
				return err
			}
		} else {
			fprintf(stdout, "Highest Severity: %s (pgx_alerts=%d)\n", strings.ToUpper(res.HighestSeverity), res.TotalFound)
			printCoverageBanner(stdout, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
			for _, a := range res.Alerts {
				fprintf(stdout, "  [%s] %s (%s %s + %s): %s\n", strings.ToUpper(a.Severity), a.RuleID, a.Gene, a.Phenotype, a.DrugName, a.Recommendation)
			}
		}

	case "duplications":
		res, err := client.CheckDuplications(ctx, rxguard.DuplicationCheckRequest{Medications: meds})
		if err != nil {
			return err
		}
		highest = res.HighestSeverity
		if *asJSON {
			if err := printJSON(stdout, res); err != nil {
				return err
			}
		} else {
			fprintf(stdout, "Highest Severity: %s (duplication_alerts=%d)\n", strings.ToUpper(res.HighestSeverity), res.TotalFound)
			printCoverageBanner(stdout, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
			for _, a := range res.Alerts {
				fprintf(stdout, "  [%s / %s] %s (%s): %s\n", strings.ToUpper(a.Severity), a.DuplicationType, a.RuleID, strings.Join(a.InvolvedDrugs, " + "), a.Management)
			}
		}

	default:
		return fmt.Errorf("unknown check engine %q (expected interactions, dosing, allergies, pgx, or duplications)", engine)
	}

	return checkSeverityGate(*failOn, highest, false, false)
}

func cmdReview(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	flagURL := fs.String("url", "", "RxGuard API base URL")
	flagKey := fs.String("api-key", "", "RxGuard API key")
	filePath := fs.String("file", "", "optional JSON RegimenReviewRequest file")
	var medSpecs, allergySpecs, geneSpecs multiFlag
	fs.Var(&medSpecs, "med", "medication as SYSTEM:CODE or SYSTEM:CODE@VALUE:UCUM:FREQ (repeatable)")
	fs.Var(&allergySpecs, "allergy", "allergy as SYSTEM:CODE[:REACTION_TYPE] (repeatable)")
	fs.Var(&geneSpecs, "gene", "genotype as GENE:PHENOTYPE (repeatable)")
	minRisk := fs.String("min-risk", "", "minimum allergy risk_level (negligible|low|moderate|high)")
	age := fs.Int("age", 0, "patient age in years")
	sex := fs.String("sex", "", "patient sex (male|female)")
	weight := fs.String("weight", "", "patient weight in kg")
	height := fs.String("height", "", "patient height in cm")
	scr := fs.String("scr", "", "patient serum creatinine in mg/dL")
	failOn := fs.String("fail-on", "", "CI gate: exit 2 if highest_severity >= threshold (minor|moderate|major|contraindicated)")
	failOnIncomplete := fs.Bool("fail-on-incomplete", false, "CI gate: exit 2 if incomplete_evaluation is true")
	asJSON := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var req rxguard.RegimenReviewRequest
	if *filePath != "" {
		raw, err := os.ReadFile(filepath.Clean(*filePath))
		if err != nil {
			return fmt.Errorf("read regimen file %s: %w", *filePath, err)
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return fmt.Errorf("parse regimen file %s: %w", *filePath, err)
		}
	}

	if len(medSpecs) > 0 {
		meds, err := parseMedSpecs(medSpecs)
		if err != nil {
			return err
		}
		req.Medications = append(req.Medications, meds...)
	}
	if len(allergySpecs) > 0 {
		als, err := parseAllergySpecs(allergySpecs)
		if err != nil {
			return err
		}
		req.Allergies = append(req.Allergies, als...)
	}
	if len(geneSpecs) > 0 {
		genes, err := parseGeneSpecs(geneSpecs)
		if err != nil {
			return err
		}
		req.Genotypes = append(req.Genotypes, genes...)
	}
	if p := buildOptionalPatient(*age, *sex, *weight, *height, *scr); p != nil {
		req.Patient = p
	}
	if *minRisk != "" {
		req.MinRiskLevel = *minRisk
	}
	if len(req.Medications) == 0 {
		return errors.New("provide --file <regimen.json> or at least one --med SYSTEM:CODE")
	}

	client, err := newClientFromFlags(*flagURL, *flagKey)
	if err != nil {
		return err
	}
	res, err := client.ReviewRegimen(ctx, req)
	if err != nil {
		return err
	}

	if *asJSON {
		if err := printJSON(stdout, res); err != nil {
			return err
		}
	} else {
		printRegimenReview(stdout, res)
	}
	return checkSeverityGate(*failOn, res.Summary.HighestSeverity, *failOnIncomplete, res.IncompleteEvaluation)
}

// checkSeverityGate returns exit code 2 when CI safety thresholds are breached.
func checkSeverityGate(failOn, highest string, failOnIncomplete, incomplete bool) error {
	if trimmed := strings.TrimSpace(failOn); trimmed != "" {
		threshold := rxguard.SeverityRank(trimmed)
		if threshold == 0 {
			return fmt.Errorf("invalid --fail-on %q (expected minor, moderate, major, or contraindicated)", failOn)
		}
		if rxguard.SeverityRank(highest) >= threshold {
			return &exitCodeError{
				code: 2,
				msg:  fmt.Sprintf("safety gate triggered: highest_severity=%s >= threshold=%s", highest, strings.ToLower(trimmed)),
			}
		}
	}
	if failOnIncomplete && incomplete {
		return &exitCodeError{
			code: 2,
			msg:  "safety gate triggered: incomplete_evaluation=true (unmapped or catalog_only medication present)",
		}
	}
	return nil
}

func parseCodeSpec(spec string) (rxguard.CodeInput, error) {
	sys, code, ok := strings.Cut(strings.TrimSpace(spec), ":")
	if !ok || strings.TrimSpace(sys) == "" || strings.TrimSpace(code) == "" {
		return rxguard.CodeInput{}, fmt.Errorf("invalid code spec %q (expected SYSTEM:CODE)", spec)
	}
	return rxguard.CodeInput{System: strings.ToUpper(strings.TrimSpace(sys)), Code: strings.TrimSpace(code)}, nil
}

// parseMedSpecs parses SYSTEM:CODE or SYSTEM:CODE@VALUE:UCUM:FREQ shorthand into MedicationInputs.
func parseMedSpecs(specs []string) ([]rxguard.MedicationInput, error) {
	out := make([]rxguard.MedicationInput, 0, len(specs))
	for _, raw := range specs {
		base, dosePart, hasDose := strings.Cut(strings.TrimSpace(raw), "@")
		ci, err := parseCodeSpec(base)
		if err != nil {
			return nil, fmt.Errorf("invalid --med %q: %w", raw, err)
		}
		item := rxguard.MedicationInput{System: ci.System, Code: ci.Code}
		if hasDose {
			parts := strings.Split(dosePart, ":")
			if len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
				return nil, fmt.Errorf("invalid dose in --med %q (expected SYSTEM:CODE@VALUE:UCUM:FREQ)", raw)
			}
			item.Dose = &rxguard.PrescribedDose{
				Value:     strings.TrimSpace(parts[0]),
				UCUM:      strings.TrimSpace(parts[1]),
				Frequency: strings.ToUpper(strings.TrimSpace(parts[2])),
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// parseAllergySpecs parses SYSTEM:CODE or SYSTEM:CODE:REACTION_TYPE into AllergyInputs.
func parseAllergySpecs(specs []string) ([]rxguard.AllergyInput, error) {
	out := make([]rxguard.AllergyInput, 0, len(specs))
	for _, raw := range specs {
		parts := strings.Split(strings.TrimSpace(raw), ":")
		if len(parts) < 2 || len(parts) > 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return nil, fmt.Errorf("invalid --allergy %q (expected SYSTEM:CODE[:REACTION_TYPE])", raw)
		}
		a := rxguard.AllergyInput{
			System: strings.ToUpper(strings.TrimSpace(parts[0])),
			Code:   strings.TrimSpace(parts[1]),
		}
		if len(parts) == 3 {
			a.ReactionType = strings.TrimSpace(parts[2])
		}
		out = append(out, a)
	}
	return out, nil
}

// parseGeneSpecs parses GENE:PHENOTYPE into GenotypeInputs.
func parseGeneSpecs(specs []string) ([]rxguard.GenotypeInput, error) {
	out := make([]rxguard.GenotypeInput, 0, len(specs))
	for _, raw := range specs {
		gene, pheno, ok := strings.Cut(strings.TrimSpace(raw), ":")
		if !ok || strings.TrimSpace(gene) == "" || strings.TrimSpace(pheno) == "" {
			return nil, fmt.Errorf("invalid --gene %q (expected GENE:PHENOTYPE)", raw)
		}
		out = append(out, rxguard.GenotypeInput{
			Gene:      strings.ToUpper(strings.TrimSpace(gene)),
			Phenotype: strings.TrimSpace(pheno),
		})
	}
	return out, nil
}

func buildOptionalPatient(age int, sex, weight, height, scr string) *rxguard.PatientInput {
	if age == 0 && strings.TrimSpace(sex) == "" && strings.TrimSpace(weight) == "" && strings.TrimSpace(height) == "" {
		return nil
	}
	return &rxguard.PatientInput{
		AgeYears:           age,
		Sex:                strings.TrimSpace(sex),
		WeightKg:           strings.TrimSpace(weight),
		HeightCm:           strings.TrimSpace(height),
		SerumCreatinineMgD: strings.TrimSpace(scr),
	}
}

// readCodesFromFile reads either 2-column CSV (system,code) or single-column SYSTEM:CODE lines.
func readCodesFromFile(path string, stdin io.Reader) ([]rxguard.CodeInput, error) {
	var r io.Reader
	if path == "-" {
		r = stdin
	} else {
		f, err := os.Open(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("open codes file %s: %w", path, err)
		}
		defer func() { _ = f.Close() }()
		r = f
	}

	br := bufio.NewReader(r)
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	var out []rxguard.CodeInput
	rowNum := 0
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read codes row %d: %w", rowNum+1, err)
		}
		rowNum++
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}
		// Skip optional header row ("system,code").
		if rowNum == 1 && strings.EqualFold(strings.TrimSpace(rec[0]), "system") {
			continue
		}
		if len(rec) >= 2 {
			sys := strings.ToUpper(strings.TrimSpace(rec[0]))
			code := strings.TrimSpace(rec[1])
			if sys != "" && code != "" {
				out = append(out, rxguard.CodeInput{System: sys, Code: code})
				continue
			}
		}
		ci, err := parseCodeSpec(rec[0])
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", rowNum, err)
		}
		out = append(out, ci)
	}
	return out, nil
}

func looksLikeUUID(s string) bool {
	return len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-'
}
