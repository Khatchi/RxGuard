package rxguard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNewClient_Validation verifies baseURL validation and functional options.
func TestNewClient_Validation(t *testing.T) {
	if _, err := NewClient("", "k"); err == nil {
		t.Fatal("expected error on empty baseURL")
	}
	if _, err := NewClient("ftp://invalid", "k"); err == nil {
		t.Fatal("expected error on non-http scheme")
	}
	c, err := NewClient("https://api.rxguard.dev/", "rxg_live_test", WithTimeout(5*time.Second), WithUserAgent("custom/1.0"))
	if err != nil {
		t.Fatalf("NewClient error: %v", err)
	}
	if c.baseURL != "https://api.rxguard.dev" || c.userAgent != "custom/1.0" || c.httpClient.Timeout != 5*time.Second {
		t.Fatalf("unexpected client configuration: %+v", c)
	}
}

// TestClient_EndpointsAndErrorHandling verifies headers, query encoding, JSON decoding, and RFC 9457 APIError parsing.
func TestClient_EndpointsAndErrorHandling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","service":"rxguard-api","version":"v2.3.0"}`))
		case r.URL.Path == "/v1/drugs/search":
			if r.Header.Get("X-API-Key") != "rxg_live_demo" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"status":401,"title":"Unauthorized","detail":"invalid key"}`))
				return
			}
			if r.URL.Query().Get("q") != "simvasttin" || r.URL.Query().Get("country") != "CA" {
				t.Errorf("unexpected search query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"dataset_version":"2026-v1","limit":10,"offset":0,"count":1,"items":[{"clinical_drug_id":"11111111-1111-1111-1111-111111111111","rxcui":"312961","canonical_name":"simvastatin 40 mg Oral Tablet","dosage_form":"Oral Tablet","route":"ORAL"}]}`))
		case r.URL.Path == "/v1/cds/regimen-review":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"dataset_version":"2026-v1","incomplete_evaluation":false,"summary":{"highest_severity":"contraindicated","interaction_count":1,"duplication_alert_count":1},"interactions":[{"rule_id":"DDI-1","severity":"contraindicated"}],"duplication_alerts":[{"rule_id":"DUP-CLASS-RAAS","severity":"contraindicated"}]}`))
		case r.URL.Path == "/v1/drugs/rxcui/missing":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"https://rxguard.dev/problems/not-found","status":404,"title":"Resource Not Found","detail":"missing drug"}`))
		case r.URL.Path == "/v1/codes/resolve":
			w.Header().Set("Content-Type", "application/problem+json")
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"status":429,"title":"Too Many Requests","detail":"quota exceeded"}`))
		case strings.HasPrefix(r.URL.Path, "/fhir/r4/MedicationKnowledge/"):
			w.Header().Set("Content-Type", "application/fhir+json")
			_, _ = w.Write([]byte(`{"resourceType":"MedicationKnowledge","id":"11111111-1111-1111-1111-111111111111"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	c, err := NewClient(srv.URL, "rxg_live_demo")
	if err != nil {
		t.Fatal(err)
	}

	health, err := c.Health(ctx)
	if err != nil || health.Version != "v2.3.0" {
		t.Fatalf("Health() = %+v, err=%v", health, err)
	}

	sr, err := c.SearchDrugs(ctx, SearchOptions{Query: "simvasttin", CountryCode: "CA", Limit: 10})
	if err != nil || sr.Count != 1 || sr.Items[0].RxCUI != "312961" {
		t.Fatalf("SearchDrugs() = %+v, err=%v", sr, err)
	}

	rev, err := c.ReviewRegimen(ctx, RegimenReviewRequest{
		Medications: []MedicationInput{{System: "RXNORM", Code: "312961"}},
	})
	if err != nil || rev.Summary.HighestSeverity != "contraindicated" || rev.Summary.DuplicationAlertCount != 1 {
		t.Fatalf("ReviewRegimen() = %+v, err=%v", rev, err)
	}

	fhirRaw, err := c.GetFHIRMedicationKnowledge(ctx, "11111111-1111-1111-1111-111111111111", "CA")
	if err != nil {
		t.Fatalf("GetFHIRMedicationKnowledge() error: %v", err)
	}
	var fhirMap map[string]any
	if err := json.Unmarshal(fhirRaw, &fhirMap); err != nil || fhirMap["resourceType"] != "MedicationKnowledge" {
		t.Fatalf("unexpected FHIR payload: %s", string(fhirRaw))
	}

	// Verify 404 NotFound predicate.
	if _, err := c.GetDrugByRxCUI(ctx, "missing", DrugLookupOptions{}); !IsNotFound(err) {
		t.Fatalf("expected IsNotFound=true, got %v", err)
	}

	// Verify 429 RateLimited predicate + Retry-After parsing.
	_, err = c.ResolveCodes(ctx, []CodeInput{{System: "RXNORM", Code: "860975"}})
	var apiErr *APIError
	if !IsRateLimited(err) || !errors.As(err, &apiErr) || apiErr.RetryAfter != 45 {
		t.Fatalf("expected 429 with RetryAfter=45, got err=%v", err)
	}

	// Verify 401 Unauthorized predicate.
	unauth, _ := NewClient(srv.URL, "")
	if _, err := unauth.SearchDrugs(ctx, SearchOptions{Query: "simvasttin"}); !IsUnauthorized(err) {
		t.Fatalf("expected IsUnauthorized=true, got %v", err)
	}
}
