package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDPDClient_FetchByDIN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/drugproduct/":
			if r.URL.Query().Get("din") == "02238682" {
				_, _ = w.Write([]byte(`[{"drug_code":57591,"drug_identification_number":"02238682","brand_name":"PLAVIX","company_name":"SANOFI-AVENTIS CANADA INC.","class_name":"Human"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/activeingredient/":
			_, _ = w.Write([]byte(`[{"ingredient_name":"CLOPIDOGREL BISULFATE","strength":"75","strength_unit":"MG"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewDPDClient(srv.URL, srv.Client())
	rec, err := client.FetchByDIN(context.Background(), "02238682")
	if err != nil {
		t.Fatalf("FetchByDIN error: %v", err)
	}
	if rec.Product.BrandName != "PLAVIX" || len(rec.Ingredients) != 1 || rec.Ingredients[0].Strength != "75" {
		t.Fatalf("unexpected DPD record: %+v", rec)
	}

	if _, err := client.FetchByDIN(context.Background(), "123"); err == nil {
		t.Fatal("expected validation error for non-8-digit DIN")
	}
}
