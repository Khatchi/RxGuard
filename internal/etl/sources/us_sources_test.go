package sources

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStreamOpenFDANDC_JSONAndZipAndLimit(t *testing.T) {
	sampleJSON := `{
		"meta": {"disclaimer": "public domain", "results": {"total": 2}},
		"results": [
			{
				"product_ndc": "0071-0155",
				"generic_name": "ATORVASTATIN CALCIUM",
				"brand_name": "LIPITOR",
				"dosage_form": "TABLET, FILM COATED",
				"route": ["ORAL"],
				"labeler_name": "Pfizer Laboratories",
				"product_type": "HUMAN PRESCRIPTION DRUG",
				"finished": true,
				"active_ingredients": [{"name": "ATORVASTATIN CALCIUM", "strength": "10 mg/1"}],
				"packaging": [{"package_ndc": "0071-0155-23", "description": "90 TABLET in 1 BOTTLE"}],
				"openfda": {"rxcui": ["617312"], "unii": ["48A5M73Z4Q"]}
			},
			{
				"product_ndc": "0069-3060",
				"generic_name": "AZITHROMYCIN",
				"brand_name": "ZITHROMAX",
				"dosage_form": "TABLET",
				"route": ["ORAL"],
				"product_type": "HUMAN PRESCRIPTION DRUG",
				"finished": true,
				"active_ingredients": [{"name": "AZITHROMYCIN", "strength": "250 mg/1"}],
				"packaging": [{"package_ndc": "0069-3060-75", "description": "6 TABLET in 1 BLISTER PACK"}],
				"openfda": {"rxcui": ["308460"], "unii": ["J2KLZ20U1M"]}
			}
		]
	}`

	var recs []OpenFDANDCRecord
	if err := StreamOpenFDANDCReader(strings.NewReader(sampleJSON), 0, func(r OpenFDANDCRecord) error {
		recs = append(recs, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamOpenFDANDCReader error: %v", err)
	}
	if len(recs) != 2 || recs[0].BrandName != "LIPITOR" || recs[1].OpenFDA.RxCUI[0] != "308460" {
		t.Fatalf("unexpected decoded records: %+v", recs)
	}

	// Verify .json.zip streaming + --limit=1 enforcement.
	zipPath := filepath.Join(t.TempDir(), "ndc.json.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, err := zw.Create("drug-ndc-0001-of-0001.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(sampleJSON)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	var limited []OpenFDANDCRecord
	if err := StreamOpenFDANDC(zipPath, 1, func(r OpenFDANDCRecord) error {
		limited = append(limited, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamOpenFDANDC(zip, limit=1) error: %v", err)
	}
	if len(limited) != 1 || limited[0].ProductNDC != "0071-0155" {
		t.Fatalf("expected 1 record (LIPITOR), got %+v", limited)
	}
}

func TestStreamFDAUNIIReader(t *testing.T) {
	tsv := "UNII\tPT\tRN\tINCHIKEY\tMF\tUNII_TYPE\n" +
		"48A5M73Z4Q\tATORVASTATIN CALCIUM\t134523-03-8\tXUKUURHRXDUEBC-KAYWLYCHSA-L\tC66H68CaF2N4O10\tCHEMICAL\n" +
		"J2KLZ20U1M\tAZITHROMYCIN\t83905-01-5\tMQTOSJVFKKJROO-BICOPXKESA-N\tC38H72N2O12\tCHEMICAL\n"

	var out []FDAUNIIRecord
	if err := StreamFDAUNIIReader(strings.NewReader(tsv), 0, func(r FDAUNIIRecord) error {
		out = append(out, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamFDAUNIIReader error: %v", err)
	}
	if len(out) != 2 || out[0].UNII != "48A5M73Z4Q" || out[0].CASNumber != "134523-03-8" {
		t.Fatalf("unexpected UNII records: %+v", out)
	}
}

func TestStreamOpenFDALabelsReader(t *testing.T) {
	sample := `{
		"results": [{
			"set_id": "set-123",
			"indications_and_usage": ["Treatment of hyperlipidemia."],
			"boxed_warning": ["None"],
			"pregnancy": ["Discontinue when pregnancy is recognized."],
			"openfda": {"product_ndc": ["0071-0155"], "rxcui": ["617312"]}
		}]
	}`
	var out []OpenFDALabelRecord
	if err := StreamOpenFDALabelsReader(strings.NewReader(sample), 0, func(r OpenFDALabelRecord) error {
		out = append(out, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamOpenFDALabelsReader error: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 label, got %d", len(out))
	}
	secs := out[0].MonographSections()
	if secs["indications_and_usage"] != "Treatment of hyperlipidemia." || secs["pregnancy_pllr"] == "" {
		t.Fatalf("unexpected monograph sections: %+v", secs)
	}
}

func TestStreamRxNormCONSOReader_ExcludesRestrictedSABs(t *testing.T) {
	// Fields: 0:RXCUI, 1:LAT, 2..10, 11:SAB, 12:TTY, 13:CODE, 14:STR, 15:SRL, 16:SUPPRESS, 17:CVF
	lines := strings.Join([]string{
		"617312|ENG||||||1|2|3|4|RXNORM|SCD|617312|atorvastatin 10 MG Oral Tablet|0|N||",
		"617312|ENG||||||1|2|3|4|ATC|IN|C10AA05|atorvastatin|0|N||",
		"617312|ENG||||||1|2|3|4|MMSL|SCD|99999|Restricted Multum Entry|3|N||",
		"617312|ENG||||||1|2|3|4|SNOMEDCT_US|PT|88888|Restricted SNOMED Entry|9|N||",
		"617312|ENG||||||1|2|3|4|RXNORM|SCD|617312|Suppressed Row|0|Y||",
	}, "\n")

	var out []RxNormConcept
	if err := StreamRxNormCONSOReader(strings.NewReader(lines), 0, func(c RxNormConcept) error {
		out = append(out, c)
		return nil
	}); err != nil {
		t.Fatalf("StreamRxNormCONSOReader error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected strictly 2 public non-suppressed concepts (RXNORM + ATC), got %d: %+v", len(out), out)
	}
	if out[0].SAB != "RXNORM" || out[1].SAB != "ATC" || out[1].Code != "C10AA05" {
		t.Fatalf("unexpected concepts: %+v", out)
	}
}
