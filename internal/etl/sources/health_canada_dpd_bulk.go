package sources

import (
	"archive/zip"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const DefaultHealthCanadaDPDBulkURL = "https://www.canada.ca/content/dam/hc-sc/documents/services/drug-health-product-compliance/drug-product-database/allfiles.zip"

// DPDBulkIngredient represents a single active ingredient row from Health Canada ingred.txt.
type DPDBulkIngredient struct {
	Name             string
	Strength         string
	StrengthUnit     string
	DosageValue      string
	DosageUnit       string
	FormattedStrength string
}

// DPDBulkProduct joins Health Canada drug.txt, ingred.txt, form.txt, route.txt, comp.txt, and status.txt.
type DPDBulkProduct struct {
	DrugCode         string
	DIN              string
	BrandName        string
	Class            string
	DosageForm       string
	Route            string
	ManufacturerName string
	MarketingStatus  string
	Ingredients      []DPDBulkIngredient
}

// LoadDPDBulk loads Health Canada DPD bulk CSV extracts from either a directory containing
// drug.txt/ingred.txt/form.txt/route.txt/status.txt/comp.txt or a zip archive (allfiles.zip).
func LoadDPDBulk(path string, limit int) ([]DPDBulkProduct, error) {
	clean := filepath.Clean(path)
	files, cleanup, err := openDPDSourceFiles(clean)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	drugReader, ok := files["drug.txt"]
	if !ok {
		return nil, fmt.Errorf("health canada dpd extract missing drug.txt in %s", clean)
	}

	productsByCode := make(map[string]*DPDBulkProduct, 1024)
	orderedCodes := make([]string, 0, 1024)

	// 1. Parse drug.txt (Human drugs only).
	if err := readDPDCSV(drugReader, func(row []string) error {
		if len(row) < 5 {
			return nil
		}
		class := strings.TrimSpace(row[2])
		if !strings.EqualFold(class, "Human") {
			return nil
		}
		if limit > 0 && len(orderedCodes) >= limit {
			return nil
		}
		code := strings.TrimSpace(row[0])
		din := strings.TrimSpace(row[3])
		brand := strings.TrimSpace(row[4])
		if code == "" || din == "" {
			return nil
		}
		if _, exists := productsByCode[code]; !exists {
			productsByCode[code] = &DPDBulkProduct{
				DrugCode:        code,
				DIN:             din,
				BrandName:       brand,
				Class:           class,
				MarketingStatus: "active",
			}
			orderedCodes = append(orderedCodes, code)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("parse dpd drug.txt: %w", err)
	}

	// 2. Join active ingredients from ingred.txt.
	if r, ok := files["ingred.txt"]; ok {
		if err := readDPDCSV(r, func(row []string) error {
			if len(row) < 6 {
				return nil
			}
			p, ok := productsByCode[strings.TrimSpace(row[0])]
			if !ok {
				return nil
			}
			ingName := strings.TrimSpace(row[2])
			strength := strings.TrimSpace(row[4])
			unit := strings.TrimSpace(row[5])
			dosageVal := ""
			dosageUnit := ""
			if len(row) > 7 {
				dosageVal = strings.TrimSpace(row[7])
			}
			if len(row) > 9 {
				dosageUnit = strings.TrimSpace(row[9])
			}
			p.Ingredients = append(p.Ingredients, DPDBulkIngredient{
				Name:              ingName,
				Strength:          strength,
				StrengthUnit:      unit,
				DosageValue:       dosageVal,
				DosageUnit:        dosageUnit,
				FormattedStrength: formatDPDStrength(strength, unit, dosageVal, dosageUnit),
			})
			return nil
		}); err != nil {
			return nil, fmt.Errorf("parse dpd ingred.txt: %w", err)
		}
	}

	// 3. Join dosage form from form.txt.
	if r, ok := files["form.txt"]; ok {
		if err := readDPDCSV(r, func(row []string) error {
			if len(row) < 3 {
				return nil
			}
			if p, ok := productsByCode[strings.TrimSpace(row[0])]; ok && p.DosageForm == "" {
				p.DosageForm = strings.TrimSpace(row[2])
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("parse dpd form.txt: %w", err)
		}
	}

	// 4. Join administration route from route.txt.
	if r, ok := files["route.txt"]; ok {
		if err := readDPDCSV(r, func(row []string) error {
			if len(row) < 3 {
				return nil
			}
			if p, ok := productsByCode[strings.TrimSpace(row[0])]; ok && p.Route == "" {
				p.Route = strings.TrimSpace(row[2])
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("parse dpd route.txt: %w", err)
		}
	}

	// 5. Join manufacturer/company from comp.txt.
	if r, ok := files["comp.txt"]; ok {
		if err := readDPDCSV(r, func(row []string) error {
			if len(row) < 4 {
				return nil
			}
			if p, ok := productsByCode[strings.TrimSpace(row[0])]; ok && p.ManufacturerName == "" {
				p.ManufacturerName = strings.TrimSpace(row[3])
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("parse dpd comp.txt: %w", err)
		}
	}

	// 6. Join current marketing status from status.txt.
	if r, ok := files["status.txt"]; ok {
		if err := readDPDCSV(r, func(row []string) error {
			if len(row) < 3 {
				return nil
			}
			p, ok := productsByCode[strings.TrimSpace(row[0])]
			if !ok {
				return nil
			}
			if strings.EqualFold(strings.TrimSpace(row[1]), "Y") {
				p.MarketingStatus = mapDPDStatus(row[2])
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("parse dpd status.txt: %w", err)
		}
	}

	out := make([]DPDBulkProduct, 0, len(orderedCodes))
	for _, code := range orderedCodes {
		out = append(out, *productsByCode[code])
	}
	return out, nil
}

// openDPDSourceFiles opens DPD CSV members from either a zip archive or a directory path.
func openDPDSourceFiles(path string) (map[string]io.Reader, func(), error) {
	readers := map[string]io.Reader{}
	var closers []io.Closer
	cleanup := func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}

	if strings.HasSuffix(strings.ToLower(path), ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return nil, cleanup, fmt.Errorf("open dpd zip %s: %w", path, err)
		}
		closers = append(closers, zr)
		for _, f := range zr.File {
			base := strings.ToLower(filepath.Base(f.Name))
			switch base {
			case "drug.txt", "ingred.txt", "form.txt", "route.txt", "comp.txt", "status.txt":
				rc, err := f.Open()
				if err != nil {
					cleanup()
					return nil, func() {}, fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				closers = append(closers, rc)
				readers[base] = rc
			}
		}
		return readers, cleanup, nil
	}

	for _, name := range []string{"drug.txt", "ingred.txt", "form.txt", "route.txt", "comp.txt", "status.txt"} {
		full := filepath.Join(path, name)
		f, err := os.Open(filepath.Clean(full))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			cleanup()
			return nil, func() {}, fmt.Errorf("open %s: %w", full, err)
		}
		closers = append(closers, f)
		readers[name] = f
	}
	return readers, cleanup, nil
}

// readDPDCSV streams Health Canada DPD comma-delimited files safely with lazy quote handling.
func readDPDCSV(r io.Reader, fn func([]string) error) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(rec) > 0 && strings.EqualFold(strings.TrimSpace(rec[0]), "DRUG_CODE") {
			continue
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
}

// formatDPDStrength joins DPD numeric/unit columns into a UCUM-parseable strength string.
func formatDPDStrength(val, unit, dosageVal, dosageUnit string) string {
	if val == "" || unit == "" {
		return ""
	}
	if dosageUnit != "" {
		if dosageVal == "" {
			dosageVal = "1"
		}
		return fmt.Sprintf("%s %s/%s %s", val, unit, dosageVal, dosageUnit)
	}
	return fmt.Sprintf("%s %s/1", val, unit)
}

// mapDPDStatus normalizes Health Canada status text into RxGuard marketing_status values.
func mapDPDStatus(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	switch {
	case strings.Contains(upper, "MARKETED"), strings.Contains(upper, "APPROVED"):
		return "active"
	case strings.Contains(upper, "CANCELLED"), strings.Contains(upper, "DORMANT"):
		return "discontinued"
	default:
		return "active"
	}
}
