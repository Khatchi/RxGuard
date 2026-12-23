package etl

import "testing"

// TestBuildCrossBorderKey_ReconcilesAcrossRegionalFormNames verifies US/CA/UK/EU form variants collapse to one key.
func TestBuildCrossBorderKey_ReconcilesAcrossRegionalFormNames(t *testing.T) {
	parts := []string{"sub-1=10:mg/1:1"}
	usKey := buildCrossBorderKey(parts, "TABLET, FILM COATED", "ORAL")
	caKey := buildCrossBorderKey(parts, "TABLET", "ORAL")
	ukKey := buildCrossBorderKey(parts, "Oral tablet", "Oral")
	euKey := buildCrossBorderKey(parts, "Film-coated tablet", "Oral use")

	if usKey != caKey || usKey != ukKey || usKey != euKey {
		t.Fatalf("expected identical cross-border keys:\nUS=%s\nCA=%s\nUK=%s\nEU=%s", usKey, caKey, ukKey, euKey)
	}
}

// TestSplitEMAStrengths verifies alignment of EMA strength strings to multi-ingredient lists.
func TestSplitEMAStrengths(t *testing.T) {
	got := splitEMAStrengths("875 mg/1; 125 mg/1", 2)
	if len(got) != 2 || got[0] != "875 mg/1" || got[1] != "125 mg/1" {
		t.Fatalf("unexpected split strengths: %+v", got)
	}
	fallback := splitEMAStrengths("", 2)
	if len(fallback) != 2 || fallback[0] != "1 1/1" {
		t.Fatalf("unexpected empty fallback strengths: %+v", fallback)
	}
}
