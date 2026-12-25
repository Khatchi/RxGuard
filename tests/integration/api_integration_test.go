//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/etl"
	"github.com/Khatchi/rxguard/internal/infra/observability"
	"github.com/Khatchi/rxguard/internal/infra/postgres"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	redisinfra "github.com/Khatchi/rxguard/internal/infra/redis"
	httpapi "github.com/Khatchi/rxguard/internal/transport/http"
	"github.com/Khatchi/rxguard/pkg/rxguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

func TestRxGuardEndToEnd(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	redisURL := os.Getenv("REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("DATABASE_URL and REDIS_URL must be set for integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	if err := postgres.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	root := repoRoot(t)
	summary, err := etl.RunSeed(ctx, pool, etl.SeedOptions{
		SeedPath:      filepath.Join(root, "data/seed/clinical_seed.yaml"),
		RulesDir:      filepath.Join(root, "data/clinical_rules"),
		CanadaDPDPath: filepath.Join(root, "data/seed/health_canada_dpd.yaml"),
		Verify:        true,
		Publish:       true,
	})
	if err != nil {
		t.Fatalf("verified seed ETL failed: %v", err)
	}
	if summary.VerifiedChecks != 30 || !summary.Published {
		t.Fatalf("expected 30 verified checks and published=true, got %+v", summary)
	}

	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("parse redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("ping redis: %v", err)
	}

	// Provision developer + free keys directly in Postgres.
	q := sqlcgen.New(pool)
	devKey, err := auth.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	freeKey, err := auth.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		gk   *auth.GeneratedKey
		tier string
	}{
		{devKey, "developer"},
		{freeKey, "free"},
	} {
		if err := q.InsertAPIKey(ctx, sqlcgen.InsertAPIKeyParams{
			KeyID:     item.gk.KeyID,
			KeyPrefix: item.gk.KeyPrefix,
			KeyHash:   item.gk.Hash,
			OwnerName: "integration-test",
			Tier:      item.tier,
		}); err != nil {
			t.Fatalf("insert test api key: %v", err)
		}
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	svc := app.NewService(pool, redisinfra.NewCache(rdb))
	router := httpapi.NewRouter(svc, logger, httpapi.RouterOptions{
		Readiness:          []httpapi.ReadinessChecker{pool},
		KeyStore:           httpapi.NewPostgresKeyStore(pool),
		RateLimiter:        redisinfra.NewRateLimiter(rdb),
		RateLimitCfg:       httpapi.RateLimitConfig{Limits: map[auth.Tier]int{auth.TierFree: 2, auth.TierDeveloper: 10000}, Window: time.Hour},
		Metrics:            metrics,
		CORSAllowedOrigins: []string{"https://app.example.com"},
		Version:            "v2.2.0-test",
		EnableTracing:      true,
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	// 1. Public docs, OpenAPI spec, security headers, build version & CORS preflight
	for _, path := range []string{"/healthz", "/readyz", "/docs", "/openapi.yaml"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s error: %v", path, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing X-Content-Type-Options: nosniff", path)
		}
		if path == "/healthz" && !strings.Contains(string(bodyBytes), `"v2.2.0-test"`) {
			t.Fatalf("GET /healthz missing version field: %s", string(bodyBytes))
		}
	}

	preReq, _ := http.NewRequest(http.MethodOptions, srv.URL+"/v1/cds/regimen-review", nil)
	preReq.Header.Set("Origin", "https://app.example.com")
	preReq.Header.Set("Access-Control-Request-Method", "POST")
	preResp, err := http.DefaultClient.Do(preReq)
	if err != nil {
		t.Fatal(err)
	}
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent || preResp.Header.Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("CORS preflight = %d / ACAO=%q, want 204 / https://app.example.com", preResp.StatusCode, preResp.Header.Get("Access-Control-Allow-Origin"))
	}

	// 2. Missing API key -> 401
	resp, err := http.Get(srv.URL + "/v1/datasets/current")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1/datasets/current = %d, want 401", resp.StatusCode)
	}

	// 3. Authenticated GET + ETag -> 304 Not Modified
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/datasets/current", nil)
	req.Header.Set("X-API-Key", devKey.Plaintext)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("expected 200 with ETag, got %d / %q", resp.StatusCode, etag)
	}

	req304, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/datasets/current", nil)
	req304.Header.Set("Authorization", "Bearer "+devKey.Plaintext)
	req304.Header.Set("If-None-Match", etag)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatal(err)
	}
	resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET = %d, want 304", resp304.StatusCode)
	}

	// 4. Atomic Redis Lua Rate Limiter (free tier limit=2 -> 3rd request 429)
	for i := 1; i <= 3; i++ {
		r, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/datasets/current", nil)
		r.Header.Set("X-API-Key", freeKey.Plaintext)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if i <= 2 && res.StatusCode != http.StatusOK {
			t.Fatalf("free req #%d = %d, want 200", i, res.StatusCode)
		}
		if i == 3 && res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("free req #3 = %d, want 429", res.StatusCode)
		}
	}

	// 5. Cross-border Regimen Review (CA DIN Clopidogrel + US RxCUI Omeprazole + Metformin + Cefazolin + SCAR + CYP2C19 PM)
	reviewBody := `{
		"medications": [
			{"system":"DIN","code":"02238682"},
			{"system":"RXNORM","code":"198051"},
			{"system":"RXNORM","code":"860975","dose":{"value":"1000","ucum":"mg","frequency":"BID"}},
			{"system":"RXNORM","code":"1665093"},
			{"system":"NDC","code":"99999-999-99"}
		],
		"allergies": [{"system":"UNII","code":"804826J2HU","reaction_type":"sjs_ten"}],
		"genotypes": [{"gene":"CYP2C19","phenotype":"PM"}],
		"patient": {"age_years":68,"sex":"female","weight_kg":"92.0","height_cm":"162.0","serum_creatinine_mg_dl":"1.6"}
	}`
	rRev, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/regimen-review", bytes.NewBufferString(reviewBody))
	rRev.Header.Set("Content-Type", "application/json")
	rRev.Header.Set("X-API-Key", devKey.Plaintext)
	resRev, err := http.DefaultClient.Do(rRev)
	if err != nil {
		t.Fatal(err)
	}
	var parsed app.RegimenReviewResponse
	if err := json.NewDecoder(resRev.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode regimen-review: %v", err)
	}
	resRev.Body.Close()
	if resRev.StatusCode != http.StatusOK {
		t.Fatalf("regimen-review status = %d, want 200", resRev.StatusCode)
	}
	if !parsed.IncompleteEvaluation || len(parsed.UnmappedInputs) != 1 {
		t.Fatalf("expected incomplete_evaluation=true with 1 unmapped input, got %+v", parsed)
	}
	if parsed.Summary.InteractionCount != 1 || parsed.Summary.DosingAlertCount != 2 || parsed.Summary.AllergyAlertCnt != 1 || parsed.Summary.PGxAlertCount != 2 {
		t.Fatalf("unexpected regimen summary: %+v", parsed.Summary)
	}
	if parsed.AllergyAlerts[0].Mechanism != "SEVERE_DELAYED_CLASS_ESCALATION" {
		t.Fatalf("expected SCAR escalation for SJS/TEN + Cefazolin, got %+v", parsed.AllergyAlerts[0])
	}

	// 6. FHIR R4 MedicationKnowledge (Clavulin / Augmentin)
	rSearch, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/drugs/search?q=clavulin", nil)
	rSearch.Header.Set("X-API-Key", devKey.Plaintext)
	resSearch, err := http.DefaultClient.Do(rSearch)
	if err != nil {
		t.Fatal(err)
	}
	var sr app.SearchResult
	_ = json.NewDecoder(resSearch.Body).Decode(&sr)
	resSearch.Body.Close()
	if len(sr.Items) == 0 {
		t.Fatal("expected Clavulin search match")
	}

	rFHIR, _ := http.NewRequest(http.MethodGet, srv.URL+"/fhir/r4/MedicationKnowledge/"+sr.Items[0].ClinicalDrugID.String(), nil)
	rFHIR.Header.Set("X-API-Key", devKey.Plaintext)
	resFHIR, err := http.DefaultClient.Do(rFHIR)
	if err != nil {
		t.Fatal(err)
	}
	fhirBytes, _ := io.ReadAll(resFHIR.Body)
	resFHIR.Body.Close()
	if resFHIR.StatusCode != http.StatusOK || !strings.HasPrefix(resFHIR.Header.Get("Content-Type"), "application/fhir+json") {
		t.Fatalf("unexpected FHIR response: status=%d ct=%q", resFHIR.StatusCode, resFHIR.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(fhirBytes), `"MedicationKnowledge"`) || !strings.Contains(string(fhirBytes), `"Clavulin-875"`) {
		t.Fatalf("unexpected FHIR payload: %s", string(fhirBytes))
	}

	// 7. Prometheus /metrics exposes RxGuard HTTP, CDS, and dataset freshness gauges
	dsSnap, err := svc.GetDatasetMetrics(ctx)
	if err != nil {
		t.Fatalf("GetDatasetMetrics failed: %v", err)
	}
	metrics.RecordDatasetSnapshot(dsSnap.AgeSeconds, dsSnap.DrugsTotal, dsSnap.ProductsTotal, dsSnap.ScreenedSubstancesTotal, dsSnap.CatalogOnlySubstancesTotal)
	mResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	mText := string(mBody)
	for _, metricName := range []string{
		"rxguard_http_requests_total",
		"rxguard_http_request_duration_seconds",
		"rxguard_cds_alerts_total",
		"rxguard_dataset_age_seconds",
		"rxguard_dataset_drugs_total",
		"rxguard_dataset_products_total",
		"rxguard_dataset_screened_substances_total",
		"rxguard_dataset_catalog_only_substances_total",
	} {
		if !strings.Contains(mText, metricName) {
			t.Fatalf("expected Prometheus metric %q in /metrics output", metricName)
		}
	}

	// 8. Stable RxCUI lookup + paginated /products + GIN-indexed typo search
	rRx, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/drugs/rxcui/860975?include=ingredients,products", nil)
	rRx.Header.Set("X-API-Key", devKey.Plaintext)
	resRx, err := http.DefaultClient.Do(rRx)
	if err != nil {
		t.Fatal(err)
	}
	var metDetail app.DrugDetail
	_ = json.NewDecoder(resRx.Body).Decode(&metDetail)
	resRx.Body.Close()
	if resRx.StatusCode != http.StatusOK || metDetail.RxCUI != "860975" || len(metDetail.Ingredients) == 0 || metDetail.Ingredients[0].CDSCoverage != "full" {
		t.Fatalf("unexpected RxCUI lookup: status=%d detail=%+v", resRx.StatusCode, metDetail)
	}

	rProd, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/drugs/"+sr.Items[0].ClinicalDrugID.String()+"/products?limit=1&offset=0", nil)
	rProd.Header.Set("X-API-Key", devKey.Plaintext)
	resProd, err := http.DefaultClient.Do(rProd)
	if err != nil {
		t.Fatal(err)
	}
	var prodPage app.DrugProductsPage
	_ = json.NewDecoder(resProd.Body).Decode(&prodPage)
	resProd.Body.Close()
	if resProd.StatusCode != http.StatusOK || prodPage.Count != 1 || prodPage.Total < 2 {
		t.Fatalf("unexpected paginated products: status=%d page=%+v", resProd.StatusCode, prodPage)
	}

	rTypo, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/drugs/search?q=simvasttin", nil)
	rTypo.Header.Set("X-API-Key", devKey.Plaintext)
	resTypo, err := http.DefaultClient.Do(rTypo)
	if err != nil {
		t.Fatal(err)
	}
	var srTypo app.SearchResult
	_ = json.NewDecoder(resTypo.Body).Decode(&srTypo)
	resTypo.Body.Close()
	if resTypo.StatusCode != http.StatusOK || len(srTypo.Items) == 0 {
		t.Fatalf("expected fuzzy typo match for simvasttin, got status=%d items=%+v", resTypo.StatusCode, srTypo.Items)
	}

	// 9. Bulk pgx.CopyFrom catalog_only drug -> CDS returns explicit unscreened_medications + incomplete_evaluation=true
	catSubID := uuid.New()
	catDrugID := uuid.New()
	catUNII := "TESTCAT001"
	catRxCUI := "9999991"
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := etl.CopySubstances(ctx, tx, []etl.BulkSubstanceRow{{
		SubstanceID:      catSubID,
		DatasetVersionID: summary.VersionID,
		UNII:             &catUNII,
		INNName:          "catalogonlydrug",
		DisplayName:      "CatalogOnlyDrug",
		SubstanceType:    "moiety",
		CDSCoverage:      "catalog_only",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := etl.CopyClinicalDrugs(ctx, tx, []etl.BulkClinicalDrugRow{{
		ClinicalDrugID:   catDrugID,
		DatasetVersionID: summary.VersionID,
		RxCUI:            &catRxCUI,
		CanonicalName:    "CatalogOnlyDrug 10 MG Oral Tablet",
		DosageForm:       "Oral Tablet",
		Route:            "ORAL",
		SearchDocument:   "CatalogOnlyDrug 10 MG Oral Tablet catalogonlydrug",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := etl.CopyClinicalDrugIngredients(ctx, tx, []etl.BulkIngredientRow{{
		ClinicalDrugID:   catDrugID,
		SubstanceID:      catSubID,
		NumeratorValue:   decimal.NewFromInt(10),
		NumeratorUCUM:    "mg",
		DenominatorValue: decimal.NewFromInt(1),
		DenominatorUCUM:  "1",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := etl.CopyExternalCodes(ctx, tx, []etl.BulkExternalCodeRow{{
		DatasetVersionID: summary.VersionID,
		CodeSystem:       "RXNORM",
		CodeValue:        catRxCUI,
		EntityType:       "clinical_drug",
		EntityID:         catDrugID,
		IsPrimary:        true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	rCov, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/regimen-review",
		bytes.NewBufferString(`{"medications":[{"system":"RXNORM","code":"9999991"}]}`))
	rCov.Header.Set("Content-Type", "application/json")
	rCov.Header.Set("X-API-Key", devKey.Plaintext)
	resCov, err := http.DefaultClient.Do(rCov)
	if err != nil {
		t.Fatal(err)
	}
	var covParsed app.RegimenReviewResponse
	_ = json.NewDecoder(resCov.Body).Decode(&covParsed)
	resCov.Body.Close()
	if resCov.StatusCode != http.StatusOK {
		t.Fatalf("catalog_only regimen-review status = %d, want 200", resCov.StatusCode)
	}
	if !covParsed.IncompleteEvaluation || len(covParsed.UnmappedInputs) != 0 || len(covParsed.UnscreenedMedications) != 1 || covParsed.CoverageSummary.CatalogOnlyCount != 1 {
		t.Fatalf("expected transparent catalog_only coverage warning, got %+v", covParsed)
	}

	// 10. Snapshot pruning preserves active version cleanly
	pruneRes, err := etl.PruneSnapshots(ctx, pool, 1)
	if err != nil {
		t.Fatalf("PruneSnapshots failed: %v", err)
	}
	if len(pruneRes.KeptVersions) != 1 || pruneRes.KeptVersions[0] != summary.VersionID {
		t.Fatalf("expected active version %s kept, got %+v", summary.VersionID, pruneRes)
	}

	// 11. Milestone 2 bulk US ETL pipeline (openFDA NDC + FDA UNII + openFDA Labels + RxNorm RRF + rejects quarantine)
	tmpDir := t.TempDir()
	ndcFixture := filepath.Join(tmpDir, "ndc.json")
	uniiFixture := filepath.Join(tmpDir, "unii.tsv")
	labelsFixture := filepath.Join(tmpDir, "labels.json")
	rxnormDir := filepath.Join(tmpDir, "rxnorm")
	rejectsFile := filepath.Join(tmpDir, "rejects.jsonl")
	if err := os.MkdirAll(rxnormDir, 0o750); err != nil {
		t.Fatal(err)
	}

	ndcJSON := `{"results":[
		{
			"product_ndc":"0071-0155","generic_name":"ATORVASTATIN CALCIUM","brand_name":"LIPITOR",
			"dosage_form":"TABLET, FILM COATED","route":["ORAL"],"labeler_name":"Pfizer",
			"marketing_category":"NDA","application_number":"NDA020702","product_type":"HUMAN PRESCRIPTION DRUG","finished":true,
			"active_ingredients":[{"name":"ATORVASTATIN CALCIUM","strength":"10 mg/1"}],
			"packaging":[{"package_ndc":"0071-0155-23","description":"90 TABLET in 1 BOTTLE"}],
			"pharm_class":["HMG-CoA Reductase Inhibitor [EPC]"],
			"openfda":{"rxcui":["617312"],"unii":["48A5M73Z4Q"],"spl_set_id":["spl-lipitor-1"]}
		},
		{
			"product_ndc":"0378-3950","generic_name":"ATORVASTATIN CALCIUM","brand_name":"Atorvastatin Calcium",
			"dosage_form":"TABLET, FILM COATED","route":["ORAL"],"labeler_name":"Mylan",
			"marketing_category":"ANDA","application_number":"ANDA091624","product_type":"HUMAN PRESCRIPTION DRUG","finished":true,
			"active_ingredients":[{"name":"ATORVASTATIN CALCIUM","strength":"10 mg/1"}],
			"packaging":[{"package_ndc":"0378-3950-77","description":"90 TABLET in 1 BOTTLE"}],
			"pharm_class":["HMG-CoA Reductase Inhibitor [EPC]"],
			"openfda":{"rxcui":["617312"],"unii":["48A5M73Z4Q"]}
		},
		{
			"product_ndc":"0069-3060","generic_name":"AZITHROMYCIN","brand_name":"ZITHROMAX",
			"dosage_form":"TABLET","route":["ORAL"],"labeler_name":"Pfizer",
			"marketing_category":"NDA","product_type":"HUMAN PRESCRIPTION DRUG","finished":true,
			"active_ingredients":[{"name":"AZITHROMYCIN","strength":"250 mg/1"}],
			"packaging":[{"package_ndc":"0069-3060-75","description":"6 TABLET in 1 BLISTER PACK"}],
			"openfda":{"rxcui":["308460"],"unii":["J2KLZ20U1M"]}
		},
		{
			"product_ndc":"9999-0001","brand_name":"Bulk API Powder","product_type":"BULK INGREDIENT","finished":false
		}
	]}`
	uniiTSV := "UNII\tPT\tRN\tINCHIKEY\tMF\tUNII_TYPE\n48A5M73Z4Q\tATORVASTATIN CALCIUM\t134523-03-8\tXUKUURHRXDUEBC-KAYWLYCHSA-L\tC66H68CaF2N4O10\tCHEMICAL\n"
	labelsJSON := `{"results":[{"set_id":"spl-lipitor-1","indications_and_usage":["Prevention of cardiovascular disease and hyperlipidemia."],"pregnancy":["Discontinue atorvastatin when pregnancy is recognized."],"openfda":{"product_ndc":["0071-0155"]}}]}`
	rxnormLines := "617312|ENG||||||1|2|3|4|RXNORM|SCD|617312|atorvastatin 10 MG Oral Tablet|0|N||\n" +
		"617312|ENG||||||1|2|3|4|ATC|IN|C10AA05|atorvastatin|0|N||\n" +
		"617312|ENG||||||1|2|3|4|MMSL|SCD|99999|Restricted Proprietary Row|3|N||\n"

	if err := os.WriteFile(ndcFixture, []byte(ndcJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uniiFixture, []byte(uniiTSV), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(labelsFixture, []byte(labelsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rxnormDir, "RXNCONSO.RRF"), []byte(rxnormLines), 0o600); err != nil {
		t.Fatal(err)
	}

	// Milestone 3 multi-region fixtures (Canada DPD bulk, UK NHS dm+d XML, EU EMA CSV) for Atorvastatin 10mg Oral Tablet.
	caDir := filepath.Join(tmpDir, "canada_dpd")
	ukDir := filepath.Join(tmpDir, "nhs_dmd")
	emaFile := filepath.Join(tmpDir, "ema.csv")
	if err := os.MkdirAll(caDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ukDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "drug.txt"), []byte("1001,Schedule F,Human,02230711,LIPITOR CA,10MG,N,123,1,2024-01-01,001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "ingred.txt"), []byte("1001,500,ATORVASTATIN CALCIUM,N,10,MG,,1,,TAB,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "form.txt"), []byte("1001,10,TABLET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "route.txt"), []byte("1001,20,ORAL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ukDir, "f_ingredient2_001.xml"), []byte(`<INGREDIENT_SUBSTANCES><ING><ISID>373444002</ISID><NM>Atorvastatin calcium</NM></ING></INGREDIENT_SUBSTANCES>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ukDir, "f_vmp2_001.xml"), []byte(`<VIRTUAL_MED_PRODUCTS><VMPS><VMP><VPID>322213003</VPID><NM>Atorvastatin 10mg tablets</NM></VMP></VMPS><VIRTUAL_PRODUCT_INGREDIENT><VPI><VPID>322213003</VPID><ISID>373444002</ISID><STRNT_NMRTR_VAL>10</STRNT_NMRTR_VAL><STRNT_NMRTR_UOMCD>258684004</STRNT_NMRTR_UOMCD></VPI></VIRTUAL_PRODUCT_INGREDIENT><DRUG_FORM><DFORM><VPID>322213003</VPID><DESC>Tablet</DESC></DFORM></DRUG_FORM><DRUG_ROUTE><DROUTE><VPID>322213003</VPID><DESC>Oral</DESC></DROUTE></DRUG_ROUTE></VIRTUAL_MED_PRODUCTS>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ukDir, "f_amp2_001.xml"), []byte(`<ACTUAL_MEDICINAL_PRODUCTS><AMPS><AMP><APID>3299911000001105</APID><VPID>322213003</VPID><NM>Lipitor 10mg UK</NM><SUPP>Pfizer UK</SUPP></AMP></AMPS></ACTUAL_MEDICINAL_PRODUCTS>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ukDir, "f_ampp2_001.xml"), []byte(`<ACTUAL_MEDICINAL_PROD_PACKS><AMPPS><AMPP><APPID>3299921000001100</APPID><APID>3299911000001105</APID><NM>Lipitor 10mg UK 28 tablet</NM></AMPP></AMPPS></ACTUAL_MEDICINAL_PROD_PACKS>`), 0o600); err != nil {
		t.Fatal(err)
	}
	emaCSV := "Category,Medicine name,Active substance,Product number,Authorisation status,ATC code,Marketing authorisation holder,Pharmaceutical form,Route of administration,Strength\n" +
		"Human,Sortis EU,atorvastatin calcium,EMEA/H/C/000123,Authorised,C10AA05,Viatris Healthcare,Film-coated tablet,Oral use,10 mg/1\n"
	if err := os.WriteFile(emaFile, []byte(emaCSV), 0o600); err != nil {
		t.Fatal(err)
	}

	// Runtime JSON RuleBundle plugin file layered on top of open YAML packs with zero Go recompilation.
	customBundlePath := filepath.Join(filepath.Dir(emaFile), "commercial_bundle.json")
	customBundleJSON := `{
		"schema_version": "1.0",
		"provider_name": "integration-commercial-bundle",
		"duplication_rules": [{
			"rule_id": "DUP-CLASS-STATIN",
			"class_label": "HMG-CoA Reductase Inhibitors (Commercial Bundle Override)",
			"severity": "major",
			"max_allowed": 1,
			"match_spec": {"atc_prefixes": ["C10AA"], "inn_list": ["simvastatin", "atorvastatin", "rosuvastatin"]},
			"clinical_rationale": "Commercial bundle override: duplicate statins elevate rhabdomyolysis risk.",
			"management": "Consolidate to a single statin."
		}]
	}`
	if err := os.WriteFile(customBundlePath, []byte(customBundleJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	ingestRes, err := etl.RunIngestGlobal(ctx, pool, etl.IngestUSOptions{
		OpenFDANDCPath:    ndcFixture,
		FDAUNIIPath:       uniiFixture,
		OpenFDALabelsPath: labelsFixture,
		RxNormDir:         rxnormDir,
		CanadaDPDBulkPath: caDir,
		NHSDMDPath:        ukDir,
		EMAMedicinesPath:  emaFile,
		RejectsPath:       rejectsFile,
		OverlaySeed: etl.SeedOptions{
			SeedPath:        filepath.Join(root, "data/seed/clinical_seed.yaml"),
			RulesDir:        filepath.Join(root, "data/clinical_rules"),
			RuleBundlePaths: []string{customBundlePath},
			CanadaDPDPath:   filepath.Join(root, "data/seed/health_canada_dpd.yaml"),
		},
		Verify:  true,
		Publish: true,
	})
	if err != nil {
		t.Fatalf("RunIngestGlobal failed: %v", err)
	}
	if ingestRes.RecordsScanned != 4 || ingestRes.RecordsRejected != 1 || ingestRes.BulkClinicalDrugs != 2 || ingestRes.BulkProductsAdded != 6 || ingestRes.VerifiedChecks != 30 {
		t.Fatalf("unexpected RunIngestGlobal summary (want 2 bulk drugs across 6 products and 30 checks): %+v", ingestRes)
	}
	if ingestRes.RegionStats["canada_dpd"].MatchedToCanonical != 1 || ingestRes.RegionStats["nhs_dmd"].MatchedToCanonical != 1 || ingestRes.RegionStats["ema_medicines"].MatchedToCanonical != 1 {
		t.Fatalf("expected CA, GB, and EU to reconcile onto canonical Atorvastatin drug: %+v", ingestRes.RegionStats)
	}
	rejBytes, err := os.ReadFile(rejectsFile)
	if err != nil || !strings.Contains(string(rejBytes), `"unfinished_product"`) {
		t.Fatalf("expected unfinished_product quarantine entry, got %q err=%v", string(rejBytes), err)
	}

	// Verify Lipitor / Atorvastatin reconciles US + CA + GB + EU under one drug, supports country=GB filter, and resolves UK SNOMED_CT.
	rBulk, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/drugs/rxcui/617312?include=ingredients,products,monograph", nil)
	rBulk.Header.Set("X-API-Key", devKey.Plaintext)
	resBulk, err := http.DefaultClient.Do(rBulk)
	if err != nil {
		t.Fatal(err)
	}
	var atorvaDetail app.DrugDetail
	_ = json.NewDecoder(resBulk.Body).Decode(&atorvaDetail)
	resBulk.Body.Close()
	if resBulk.StatusCode != http.StatusOK || atorvaDetail.CanonicalName != "atorvastatin 10 MG Oral Tablet" || len(atorvaDetail.Products) != 5 {
		t.Fatalf("unexpected global atorvastatin detail (want 5 products across US/CA/GB/EU): status=%d detail=%+v", resBulk.StatusCode, atorvaDetail)
	}

	rResolveMulti, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/codes/resolve",
		bytes.NewBufferString(`{"codes":[{"system":"NDC","code":"0071-0155-23"},{"system":"DIN","code":"02230711"},{"system":"SNOMED_CT","code":"3299921000001100"}]}`))
	rResolveMulti.Header.Set("Content-Type", "application/json")
	rResolveMulti.Header.Set("X-API-Key", devKey.Plaintext)
	resResolveMulti, err := http.DefaultClient.Do(rResolveMulti)
	if err != nil {
		t.Fatal(err)
	}
	var resolvedMulti app.ResolveResult
	_ = json.NewDecoder(resResolveMulti.Body).Decode(&resolvedMulti)
	resResolveMulti.Body.Close()
	if resResolveMulti.StatusCode != http.StatusOK || len(resolvedMulti.Resolved) != 3 || len(resolvedMulti.Unmapped) != 0 {
		t.Fatalf("expected US NDC + CA DIN + UK SNOMED_CT to resolve cleanly, got status=%d resp=%+v", resResolveMulti.StatusCode, resolvedMulti)
	}
	hasMonograph := false
	for _, p := range atorvaDetail.Products {
		if strings.Contains(string(p.MonographSections), "hyperlipidemia") {
			hasMonograph = true
		}
	}
	if !hasMonograph {
		t.Fatalf("expected FDA SPL monograph attached to Lipitor product: %+v", atorvaDetail.Products)
	}

	// Verify bulk Atorvastatin automatically bound expanded SLCO1B1 PGx rule (partial coverage) while uncurated Azithromycin remains catalog_only.
	rBulkCDS, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/regimen-review",
		bytes.NewBufferString(`{"medications":[{"system":"NDC","code":"0071-0155-23"},{"system":"NDC","code":"0069-3060-75"},{"system":"RXNORM","code":"860975"}],"genotypes":[{"gene":"SLCO1B1","phenotype":"PF"}]}`))
	rBulkCDS.Header.Set("Content-Type", "application/json")
	rBulkCDS.Header.Set("X-API-Key", devKey.Plaintext)
	resBulkCDS, err := http.DefaultClient.Do(rBulkCDS)
	if err != nil {
		t.Fatal(err)
	}
	var bulkCDSParsed app.RegimenReviewResponse
	_ = json.NewDecoder(resBulkCDS.Body).Decode(&bulkCDSParsed)
	resBulkCDS.Body.Close()
	if resBulkCDS.StatusCode != http.StatusOK || !bulkCDSParsed.IncompleteEvaluation || bulkCDSParsed.CoverageSummary.ScreenedCount != 1 || bulkCDSParsed.CoverageSummary.PartialCount != 1 || bulkCDSParsed.CoverageSummary.CatalogOnlyCount != 1 || len(bulkCDSParsed.PGxAlerts) != 1 {
		t.Fatalf("expected 1 screened + 1 partial (Atorvastatin PGx alert) + 1 catalog_only (Azithromycin), got status=%d resp=%+v", resBulkCDS.StatusCode, bulkCDSParsed)
	}

	// 11. Therapeutic Duplication endpoint + cross-catalog (curated Simvastatin + bulk Atorvastatin) + commercial bundle override
	rDupExact, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/duplications/check",
		bytes.NewBufferString(`{"medications":[{"system":"RXNORM","code":"617296"},{"system":"UNII","code":"804826J2HU"}]}`))
	rDupExact.Header.Set("Content-Type", "application/json")
	rDupExact.Header.Set("X-API-Key", devKey.Plaintext)
	resDupExact, err := http.DefaultClient.Do(rDupExact)
	if err != nil {
		t.Fatal(err)
	}
	var dupExactResp app.DuplicationCheckResponse
	_ = json.NewDecoder(resDupExact.Body).Decode(&dupExactResp)
	resDupExact.Body.Close()
	if resDupExact.StatusCode != http.StatusOK || dupExactResp.TotalFound != 1 || dupExactResp.HighestSeverity != "major" || dupExactResp.Alerts[0].DuplicationType != "exact_ingredient" {
		t.Fatalf("expected exact Augmentin+Amoxicillin duplication alert, got status=%d resp=%+v", resDupExact.StatusCode, dupExactResp)
	}

	rDupStatin, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/duplications/check",
		bytes.NewBufferString(`{"medications":[{"system":"RXNORM","code":"312961"},{"system":"NDC","code":"0071-0155-23"}]}`))
	rDupStatin.Header.Set("Content-Type", "application/json")
	rDupStatin.Header.Set("X-API-Key", devKey.Plaintext)
	resDupStatin, err := http.DefaultClient.Do(rDupStatin)
	if err != nil {
		t.Fatal(err)
	}
	var dupStatinResp app.DuplicationCheckResponse
	_ = json.NewDecoder(resDupStatin.Body).Decode(&dupStatinResp)
	resDupStatin.Body.Close()
	if resDupStatin.StatusCode != http.StatusOK || dupStatinResp.TotalFound != 1 || dupStatinResp.Alerts[0].RuleID != "DUP-CLASS-STATIN" || !strings.Contains(dupStatinResp.Alerts[0].ClassLabel, "Commercial Bundle Override") {
		t.Fatalf("expected DUP-CLASS-STATIN with commercial bundle override across curated+bulk statins, got status=%d resp=%+v", resDupStatin.StatusCode, dupStatinResp)
	}

	// Route-excluded NSAIDs (oral Ibuprofen + topical Diclofenac) must emit zero duplication alerts.
	rDupRoute, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/cds/duplications/check",
		bytes.NewBufferString(`{"medications":[{"system":"RXNORM","code":"197806"},{"system":"RXNORM","code":"855635"}]}`))
	rDupRoute.Header.Set("Content-Type", "application/json")
	rDupRoute.Header.Set("X-API-Key", devKey.Plaintext)
	resDupRoute, err := http.DefaultClient.Do(rDupRoute)
	if err != nil {
		t.Fatal(err)
	}
	var dupRouteResp app.DuplicationCheckResponse
	_ = json.NewDecoder(resDupRoute.Body).Decode(&dupRouteResp)
	resDupRoute.Body.Close()
	if resDupRoute.StatusCode != http.StatusOK || dupRouteResp.TotalFound != 0 || dupRouteResp.HighestSeverity != "none" {
		t.Fatalf("expected topical diclofenac excluded from NSAID duplication, got status=%d resp=%+v", resDupRoute.StatusCode, dupRouteResp)
	}

	// 12. API Key lifecycle: ListAPIKeys + immediate RevokeAPIKeyByPrefix (200 OK -> 401 Unauthorized)
	tempKey, err := auth.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.InsertAPIKey(ctx, sqlcgen.InsertAPIKeyParams{
		KeyID:     tempKey.KeyID,
		KeyPrefix: tempKey.KeyPrefix,
		KeyHash:   tempKey.Hash,
		OwnerName: "revoke-test",
		Tier:      "developer",
	}); err != nil {
		t.Fatalf("insert temp key: %v", err)
	}
	rBefore, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/datasets/current", nil)
	rBefore.Header.Set("X-API-Key", tempKey.Plaintext)
	resBefore, err := http.DefaultClient.Do(rBefore)
	if err != nil {
		t.Fatal(err)
	}
	resBefore.Body.Close()
	if resBefore.StatusCode != http.StatusOK {
		t.Fatalf("temp key before revoke = %d, want 200", resBefore.StatusCode)
	}
	if keys, err := q.ListAPIKeys(ctx); err != nil || len(keys) == 0 {
		t.Fatalf("ListAPIKeys failed: len=%d err=%v", len(keys), err)
	}
	if revoked, err := q.RevokeAPIKeyByPrefix(ctx, tempKey.KeyPrefix); err != nil || revoked.IsActive {
		t.Fatalf("RevokeAPIKeyByPrefix failed: revoked=%+v err=%v", revoked, err)
	}
	rAfter, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/datasets/current", nil)
	rAfter.Header.Set("X-API-Key", tempKey.Plaintext)
	resAfter, err := http.DefaultClient.Do(rAfter)
	if err != nil {
		t.Fatal(err)
	}
	resAfter.Body.Close()
	if resAfter.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked key status = %d, want 401", resAfter.StatusCode)
	}

	// 13. Public Go Client SDK (pkg/rxguard) live wire-contract verification
	sdk, err := rxguard.NewClient(srv.URL, devKey.Plaintext)
	if err != nil {
		t.Fatalf("rxguard.NewClient error: %v", err)
	}
	if h, err := sdk.Health(ctx); err != nil || h.Version != "v2.2.0-test" {
		t.Fatalf("sdk.Health failed: %+v err=%v", h, err)
	}
	if ds, err := sdk.CurrentDataset(ctx); err != nil || ds.VersionID == "" {
		t.Fatalf("sdk.CurrentDataset failed: %+v err=%v", ds, err)
	}
	sdkSearch, err := sdk.SearchDrugs(ctx, rxguard.SearchOptions{Query: "simvasttin", Limit: 5})
	if err != nil || sdkSearch.Count == 0 {
		t.Fatalf("sdk.SearchDrugs failed: %+v err=%v", sdkSearch, err)
	}
	sdkDrug, err := sdk.GetDrugByRxCUI(ctx, "860975", rxguard.DrugLookupOptions{IncludeIngredients: true, IncludeProducts: true})
	if err != nil || len(sdkDrug.Ingredients) == 0 {
		t.Fatalf("sdk.GetDrugByRxCUI failed: %+v err=%v", sdkDrug, err)
	}
	if _, err := sdk.ListDrugProducts(ctx, sdkDrug.ClinicalDrugID, rxguard.ProductsOptions{Limit: 10}); err != nil {
		t.Fatalf("sdk.ListDrugProducts failed: %v", err)
	}
	if _, err := sdk.GetSubstance(ctx, sdkDrug.Ingredients[0].SubstanceID); err != nil {
		t.Fatalf("sdk.GetSubstance failed: %v", err)
	}
	if _, err := sdk.GetFHIRMedicationKnowledge(ctx, sdkDrug.ClinicalDrugID, ""); err != nil {
		t.Fatalf("sdk.GetFHIRMedicationKnowledge failed: %v", err)
	}
	if res, err := sdk.ResolveCodes(ctx, []rxguard.CodeInput{{System: "DIN", Code: "02238682"}}); err != nil || len(res.Resolved) != 1 {
		t.Fatalf("sdk.ResolveCodes failed: %+v err=%v", res, err)
	}
	sdkDup, err := sdk.CheckDuplications(ctx, rxguard.DuplicationCheckRequest{
		Medications: []rxguard.MedicationInput{{System: "RXNORM", Code: "617296"}, {System: "UNII", Code: "804826J2HU"}},
	})
	if err != nil || sdkDup.TotalFound != 1 || sdkDup.HighestSeverity != "major" {
		t.Fatalf("sdk.CheckDuplications failed: %+v err=%v", sdkDup, err)
	}
	sdkRev, err := sdk.ReviewRegimen(ctx, rxguard.RegimenReviewRequest{
		Medications: []rxguard.MedicationInput{{System: "DIN", Code: "02238682"}, {System: "RXNORM", Code: "198051"}},
		Genotypes:   []rxguard.GenotypeInput{{Gene: "CYP2C19", Phenotype: "PM"}},
	})
	if err != nil || sdkRev.Summary.HighestSeverity != "contraindicated" || sdkRev.Summary.InteractionCount != 1 {
		t.Fatalf("sdk.ReviewRegimen failed: %+v err=%v", sdkRev, err)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}
