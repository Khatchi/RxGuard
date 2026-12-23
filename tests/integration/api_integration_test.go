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
		SeedPath:         filepath.Join(root, "data/seed/clinical_seed.yaml"),
		DDIRulesPath:     filepath.Join(root, "data/clinical_rules/ddi/high_priority.yaml"),
		DosingRulesPath:  filepath.Join(root, "data/clinical_rules/dosing/renal_and_high_alert.yaml"),
		AllergyRulesPath: filepath.Join(root, "data/clinical_rules/allergy/beta_lactam_r1.yaml"),
		PGxRulesPath:     filepath.Join(root, "data/clinical_rules/pgx/cpic_level_a.yaml"),
		CanadaDPDPath:    filepath.Join(root, "data/seed/health_canada_dpd.yaml"),
		Verify:           true,
		Publish:          true,
	})
	if err != nil {
		t.Fatalf("verified seed ETL failed: %v", err)
	}
	if summary.VerifiedChecks != 7 || !summary.Published {
		t.Fatalf("expected 7 verified checks and published=true, got %+v", summary)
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
		Readiness:     []httpapi.ReadinessChecker{pool},
		KeyStore:      httpapi.NewPostgresKeyStore(pool),
		RateLimiter:   redisinfra.NewRateLimiter(rdb),
		RateLimitCfg:  httpapi.RateLimitConfig{Limits: map[auth.Tier]int{auth.TierFree: 2, auth.TierDeveloper: 10000}, Window: time.Hour},
		Metrics:       metrics,
		EnableTracing: true,
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	// 1. Public docs & OpenAPI spec
	for _, path := range []string{"/healthz", "/readyz", "/docs", "/openapi.yaml"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s error: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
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
	if parsed.Summary.InteractionCount != 1 || parsed.Summary.DosingAlertCount != 2 || parsed.Summary.AllergyAlertCnt != 1 || parsed.Summary.PGxAlertCount != 1 {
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

	// 7. Prometheus /metrics exposes RxGuard HTTP + CDS counters
	mResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	mText := string(mBody)
	for _, metricName := range []string{"rxguard_http_requests_total", "rxguard_http_request_duration_seconds", "rxguard_cds_alerts_total"} {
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
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}
