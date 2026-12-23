package sources

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const DefaultOpenFDANDCBulkURL = "https://download.open.fda.gov/drug/ndc/drug-ndc-0001-of-0001.json.zip"

type OpenFDANDCRecord struct {
	ProductNDC         string                    `json:"product_ndc"`
	GenericName        string                    `json:"generic_name"`
	BrandName          string                    `json:"brand_name"`
	BrandNameBase      string                    `json:"brand_name_base"`
	DosageForm         string                    `json:"dosage_form"`
	Route              []string                  `json:"route"`
	LabelerName        string                    `json:"labeler_name"`
	MarketingCategory  string                    `json:"marketing_category"`
	ApplicationNumber  string                    `json:"application_number"`
	MarketingStartDate string                    `json:"marketing_start_date"`
	MarketingEndDate   string                    `json:"marketing_end_date"`
	ProductType        string                    `json:"product_type"`
	Finished           bool                      `json:"finished"`
	ActiveIngredients  []OpenFDAActiveIngredient `json:"active_ingredients"`
	Packaging          []OpenFDAPackaging        `json:"packaging"`
	PharmClass         []string                  `json:"pharm_class"`
	OpenFDA            OpenFDAMetadata           `json:"openfda"`
}

type OpenFDAActiveIngredient struct {
	Name     string `json:"name"`
	Strength string `json:"strength"`
}

type OpenFDAPackaging struct {
	PackageNDC  string `json:"package_ndc"`
	Description string `json:"description"`
}

type OpenFDAMetadata struct {
	RxCUI            []string `json:"rxcui"`
	UNII             []string `json:"unii"`
	SPLSetID         []string `json:"spl_set_id"`
	ManufacturerName []string `json:"manufacturer_name"`
}

// StreamOpenFDANDC streams records from an openFDA NDC bulk .json or .json.zip file
// using O(1) streaming JSON decoding. limit <= 0 streams all records.
func StreamOpenFDANDC(path string, limit int, fn func(OpenFDANDCRecord) error) error {
	clean := filepath.Clean(path)
	if strings.HasSuffix(strings.ToLower(clean), ".zip") {
		zr, err := zip.OpenReader(clean)
		if err != nil {
			return fmt.Errorf("open openfda ndc zip %s: %w", clean, err)
		}
		defer func() { _ = zr.Close() }()

		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".json") {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				err = StreamOpenFDANDCReader(rc, limit, fn)
				_ = rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .json entry found inside %s", clean)
	}

	f, err := os.Open(clean)
	if err != nil {
		return fmt.Errorf("open openfda ndc file %s: %w", clean, err)
	}
	defer func() { _ = f.Close() }()
	return StreamOpenFDANDCReader(f, limit, fn)
}

// StreamOpenFDANDCReader streams records from an openFDA bulk JSON object {"results": [...]}.
func StreamOpenFDANDCReader(r io.Reader, limit int, fn func(OpenFDANDCRecord) error) error {
	dec := json.NewDecoder(r)
	if err := seekJSONArrayField(dec, "results"); err != nil {
		return fmt.Errorf("seek openfda ndc results array: %w", err)
	}

	count := 0
	for dec.More() {
		if limit > 0 && count >= limit {
			return nil
		}
		var rec OpenFDANDCRecord
		if err := dec.Decode(&rec); err != nil {
			return fmt.Errorf("decode openfda ndc record #%d: %w", count+1, err)
		}
		if err := fn(rec); err != nil {
			return err
		}
		count++
	}
	return nil
}

// seekJSONArrayField advances a json.Decoder to the opening '[' of the named top-level array field.
func seekJSONArrayField(dec *json.Decoder, field string) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("expected top-level JSON object, got %v", tok)
	}

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("expected object key, got %v", keyTok)
		}
		if key == field {
			arrTok, err := dec.Token()
			if err != nil {
				return err
			}
			if d, ok := arrTok.(json.Delim); !ok || d != '[' {
				return fmt.Errorf("field %q is not a JSON array", field)
			}
			return nil
		}
		// Skip non-target top-level fields (such as "meta") cleanly.
		var discard json.RawMessage
		if err := dec.Decode(&discard); err != nil {
			return err
		}
	}
	return fmt.Errorf("field %q not found in JSON object", field)
}
