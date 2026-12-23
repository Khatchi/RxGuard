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

const maxMonographSectionBytes = 8192

type OpenFDALabelRecord struct {
	SetID                   string           `json:"set_id"`
	IndicationsAndUsage     []string         `json:"indications_and_usage"`
	BoxedWarning            []string         `json:"boxed_warning"`
	Contraindications       []string         `json:"contraindications"`
	WarningsAndPrecautions  []string         `json:"warnings_and_precautions"`
	AdverseReactions        []string         `json:"adverse_reactions"`
	Pregnancy               []string         `json:"pregnancy"`
	Lactation               []string         `json:"lactation"`
	DosageAndAdministration []string         `json:"dosage_and_administration"`
	DrugInteractions        []string         `json:"drug_interactions"`
	OpenFDA                 OpenFDALabelMeta `json:"openfda"`
}

type OpenFDALabelMeta struct {
	ProductNDC []string `json:"product_ndc"`
	PackageNDC []string `json:"package_ndc"`
	SPLSetID   []string `json:"spl_set_id"`
	RxCUI      []string `json:"rxcui"`
}

// MonographSections compacts FDA SPL label arrays into bounded JSON-ready section summaries.
func (r OpenFDALabelRecord) MonographSections() map[string]string {
	out := make(map[string]string)
	add := func(key string, parts []string) {
		if len(parts) == 0 {
			return
		}
		joined := strings.TrimSpace(strings.Join(parts, "\n\n"))
		if joined == "" {
			return
		}
		if len(joined) > maxMonographSectionBytes {
			joined = strings.TrimSpace(joined[:maxMonographSectionBytes]) + "..."
		}
		out[key] = joined
	}
	add("indications_and_usage", r.IndicationsAndUsage)
	add("boxed_warning", r.BoxedWarning)
	add("contraindications", r.Contraindications)
	add("warnings_and_precautions", r.WarningsAndPrecautions)
	add("adverse_reactions", r.AdverseReactions)
	add("pregnancy_pllr", r.Pregnancy)
	add("lactation_pllr", r.Lactation)
	add("dosage_and_administration", r.DosageAndAdministration)
	add("drug_interactions", r.DrugInteractions)
	return out
}

// StreamOpenFDALabels streams openFDA Drug Label (DailyMed SPL) records from a .json or .json.zip file.
func StreamOpenFDALabels(path string, limit int, fn func(OpenFDALabelRecord) error) error {
	clean := filepath.Clean(path)
	if strings.HasSuffix(strings.ToLower(clean), ".zip") {
		zr, err := zip.OpenReader(clean)
		if err != nil {
			return fmt.Errorf("open openfda labels zip %s: %w", clean, err)
		}
		defer func() { _ = zr.Close() }()

		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".json") {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				err = StreamOpenFDALabelsReader(rc, limit, fn)
				_ = rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .json entry found inside %s", clean)
	}

	f, err := os.Open(clean)
	if err != nil {
		return fmt.Errorf("open openfda labels file %s: %w", clean, err)
	}
	defer func() { _ = f.Close() }()
	return StreamOpenFDALabelsReader(f, limit, fn)
}

func StreamOpenFDALabelsReader(r io.Reader, limit int, fn func(OpenFDALabelRecord) error) error {
	dec := json.NewDecoder(r)
	if err := seekJSONArrayField(dec, "results"); err != nil {
		return fmt.Errorf("seek openfda labels results array: %w", err)
	}

	count := 0
	for dec.More() {
		if limit > 0 && count >= limit {
			return nil
		}
		var rec OpenFDALabelRecord
		if err := dec.Decode(&rec); err != nil {
			return fmt.Errorf("decode openfda label record #%d: %w", count+1, err)
		}
		if err := fn(rec); err != nil {
			return err
		}
		count++
	}
	return nil
}
