package terminology

import "testing"

func TestParseStrength(t *testing.T) {
	tests := []struct {
		raw     string
		wantNV  string
		wantNU  string
		wantDV  string
		wantDU  string
		wantErr bool
	}{
		{raw: "500 mg/1", wantNV: "500", wantNU: "mg", wantDV: "1", wantDU: "1"},
		{raw: "250 mg/5 mL", wantNV: "250", wantNU: "mg", wantDV: "5", wantDU: "mL"},
		{raw: "10 MG/mL", wantNV: "10", wantNU: "mg", wantDV: "1", wantDU: "mL"},
		{raw: "25 mcg/1", wantNV: "25", wantNU: "ug", wantDV: "1", wantDU: "1"},
		{raw: "1000 [iU]/1", wantNV: "1000", wantNU: "[iU]", wantDV: "1", wantDU: "1"},
		{raw: "0.5 %", wantNV: "0.5", wantNU: "%", wantDV: "1", wantDU: "1"},
		{raw: "20 mg/1 TAB", wantNV: "20", wantNU: "mg", wantDV: "1", wantDU: "1"},
		{raw: "10 mg/g", wantNV: "10", wantNU: "mg", wantDV: "1", wantDU: "g"},
		{raw: "", wantErr: true},
		{raw: "0 mg/1", wantErr: true},
		{raw: "0.0000001 mg/1", wantErr: true},
		{raw: "100000000 mg/1", wantErr: true},
		{raw: "mg/1", wantErr: true},
		{raw: "500", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := ParseStrength(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseStrength(%q) succeeded (%+v), want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseStrength(%q) unexpected error: %v", tc.raw, err)
			}
			if got.NumeratorValue.String() != tc.wantNV || got.NumeratorUCUM != tc.wantNU ||
				got.DenominatorValue.String() != tc.wantDV || got.DenominatorUCUM != tc.wantDU {
				t.Fatalf("ParseStrength(%q) = %s %s / %s %s, want %s %s / %s %s",
					tc.raw,
					got.NumeratorValue, got.NumeratorUCUM, got.DenominatorValue, got.DenominatorUCUM,
					tc.wantNV, tc.wantNU, tc.wantDV, tc.wantDU,
				)
			}
		})
	}
}

func TestNormalizeRoute(t *testing.T) {
	if got := NormalizeRoute("ORAL"); got != "ORAL" {
		t.Fatalf("got %q, want ORAL", got)
	}
	if got := NormalizeRoute("RESPIRATORY (INHALATION)"); got != "INHALATION" {
		t.Fatalf("got %q, want INHALATION", got)
	}
	if got := NormalizeRoute("CUTANEOUS"); got != "TOPICAL" {
		t.Fatalf("got %q, want TOPICAL", got)
	}
	if got := NormalizeRoute(""); got != "UNKNOWN" {
		t.Fatalf("got %q, want UNKNOWN", got)
	}
}

func TestNormalizeDosageFormFamily(t *testing.T) {
	cases := map[string]string{
		"TABLET, FILM COATED": "TABLET",
		"Film-coated tablet":  "TABLET",
		"Oral tablet":         "TABLET",
		"CAPSULE, DELAYED":    "CAPSULE",
		"Topical Gel":         "GEL",
		"Solution for infusion": "SOLUTION",
		"":                    "UNKNOWN",
	}
	for in, want := range cases {
		if got := NormalizeDosageFormFamily(in); got != want {
			t.Fatalf("NormalizeDosageFormFamily(%q) = %q, want %q", in, got, want)
		}
	}
}
