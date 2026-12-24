package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMetrics_DatasetSnapshotGauges verifies dataset freshness and catalog coverage Prometheus output.
func TestMetrics_DatasetSnapshotGauges(t *testing.T) {
	m := NewMetrics()
	m.RecordDatasetSnapshot(120.5, 24285, 111166, 22, 5984)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	m.Handler().ServeHTTP(rec, req)

	body := rec.Body.String()
	for _, want := range []string{
		"rxguard_dataset_age_seconds 120.5",
		"rxguard_dataset_drugs_total 24285",
		"rxguard_dataset_products_total 111166",
		"rxguard_dataset_screened_substances_total 22",
		"rxguard_dataset_catalog_only_substances_total 5984",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected metric line %q in /metrics output:\n%s", want, body)
		}
	}
}
