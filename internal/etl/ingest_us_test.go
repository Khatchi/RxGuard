package etl

import "testing"

func TestParseOpenFDAPharmClass(t *testing.T) {
	sys, code, name, ok := parseOpenFDAPharmClass("HMG-CoA Reductase Inhibitor [EPC]")
	if !ok || sys != "FDA_EPC" || code != "HMG_COA_REDUCTASE_INHIBITOR" || name != "HMG-CoA Reductase Inhibitor" {
		t.Fatalf("unexpected EPC parse: sys=%q code=%q name=%q ok=%v", sys, code, name, ok)
	}

	sys, code, name, ok = parseOpenFDAPharmClass("Cyclooxygenase Inhibitors [MoA]")
	if !ok || sys != "FDA_MOA" || code != "CYCLOOXYGENASE_INHIBITORS" || name != "Cyclooxygenase Inhibitors" {
		t.Fatalf("unexpected MoA parse: sys=%q code=%q name=%q ok=%v", sys, code, name, ok)
	}

	if _, _, _, ok := parseOpenFDAPharmClass("Unclassified Tag"); ok {
		t.Fatal("expected false for unknown pharm class tag")
	}
}

func TestSelectPreferredRxCUI(t *testing.T) {
	scds := map[string]string{"617312": "atorvastatin 10 MG Oral Tablet"}
	if got := selectPreferredRxCUI([]string{"999999", "617312"}, scds); got != "617312" {
		t.Fatalf("got %q, want SCD 617312", got)
	}
	if got := selectPreferredRxCUI([]string{"12345"}, map[string]string{}); got != "12345" {
		t.Fatalf("got %q, want fallback 12345", got)
	}
}
