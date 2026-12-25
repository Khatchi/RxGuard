package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseShorthandSpecs verifies --med, --allergy, and --gene shorthand flag parsers.
func TestParseShorthandSpecs(t *testing.T) {
	meds, err := parseMedSpecs([]string{"DIN:02238682", "RXNORM:860975@1000:mg:BID"})
	if err != nil {
		t.Fatalf("parseMedSpecs error: %v", err)
	}
	if len(meds) != 2 || meds[0].System != "DIN" || meds[1].Dose == nil || meds[1].Dose.Frequency != "BID" {
		t.Fatalf("unexpected parsed meds: %+v", meds)
	}

	als, err := parseAllergySpecs([]string{"UNII:804826J2HU:sjs_ten", "UNII:804826J2HU"})
	if err != nil || len(als) != 2 || als[0].ReactionType != "sjs_ten" || als[1].ReactionType != "" {
		t.Fatalf("unexpected parsed allergies: %+v err=%v", als, err)
	}

	genes, err := parseGeneSpecs([]string{"cyp2c19:PM"})
	if err != nil || len(genes) != 1 || genes[0].Gene != "CYP2C19" || genes[0].Phenotype != "PM" {
		t.Fatalf("unexpected parsed genotypes: %+v err=%v", genes, err)
	}
}

// TestMetrics_Offline verifies zero-server local CrCl and CKD-EPI 2021 calculation.
func TestMetrics_Offline(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{
		"metrics", "--age", "68", "--sex", "female", "--weight", "92.0", "--height", "162.0", "--scr", "1.6",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("offline metrics exit=%d stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "36.8") || !strings.Contains(out, "34.9") {
		t.Fatalf("expected CrCl 36.8 and eGFR 34.9 in offline output:\n%s", out)
	}
}

// TestConfig_SaveAndMask verifies config persistence and secret masking.
func TestConfig_SaveAndMask(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("RXGUARD_CONFIG", cfgFile)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"config", "set", "--url", "https://api.rxguard.dev", "--api-key", "rxg_live_a1b2c3d4_supersecretvalue"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("config set failed: %s", stderr.String())
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"config", "show"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("config show failed: %s", stderr.String())
	}
	if strings.Contains(stdout.String(), "supersecretvalue") || !strings.Contains(stdout.String(), "rxg_live_a1b2c3d4_****") {
		t.Fatalf("expected masked key in config show output:\n%s", stdout.String())
	}
}

// TestCodesResolve_CSVAndReviewCIGate verifies CSV batch resolution and --fail-on exit code 2.
func TestCodesResolve_CSVAndReviewCIGate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/codes/resolve":
			_, _ = w.Write([]byte(`{"dataset_version":"2026-v1","resolved":[{"system":"DIN","input_code":"02238682","normalized_code":"02238682","matches":[{"entity_type":"clinical_drug","entity_id":"11111111-1111-1111-1111-111111111111"}]}],"unmapped":[{"field":"codes[1]","system":"NDC","code":"99999-999-99","reason":"code_not_found"}]}`))
		case "/v1/cds/regimen-review":
			_, _ = w.Write([]byte(`{"dataset_version":"2026-v1","incomplete_evaluation":true,"summary":{"highest_severity":"contraindicated","interaction_count":1},"interactions":[{"rule_id":"DDI-1","severity":"contraindicated","involved_drugs":["Clarithromycin","Simvastatin"],"management":"Avoid."}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	csvPath := filepath.Join(t.TempDir(), "codes.csv")
	if err := os.WriteFile(csvPath, []byte("system,code\nDIN,02238682\nNDC,99999-999-99\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"codes", "resolve", "--url", srv.URL, "--api-key", "rxg_live_test", "--file", csvPath}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "02238682") || !strings.Contains(stdout.String(), "99999-999-99") {
		t.Fatalf("codes resolve csv failed: code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	// CI safety gate: --fail-on contraindicated must exit with code 2.
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{
		"review", "--url", srv.URL, "--api-key", "rxg_live_test",
		"--med", "DIN:02238682", "--fail-on", "contraindicated",
	}, strings.NewReader(""), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected exit code 2 on contraindicated CI gate, got %d (stderr=%s)", code, stderr.String())
	}
}
