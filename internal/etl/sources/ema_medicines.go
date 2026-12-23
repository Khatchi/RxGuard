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

// EMAMedicineRecord represents a single human medicine from an EMA EPAR/medicines bulk export.
type EMAMedicineRecord struct {
	ProductNumber    string
	MedicineName     string
	ActiveSubstances []string
	Strength         string
	DosageForm       string
	Route            string
	ATCCode          string
	HolderName       string
	MarketingStatus  string
}

// StreamEMAMedicines streams human medicine rows from an EMA CSV, TSV, or ZIP archive.
func StreamEMAMedicines(path string, limit int, fn func(EMAMedicineRecord) error) error {
	clean := filepath.Clean(path)
	if strings.HasSuffix(strings.ToLower(clean), ".zip") {
		zr, err := zip.OpenReader(clean)
		if err != nil {
			return fmt.Errorf("open ema zip %s: %w", clean, err)
		}
		defer func() { _ = zr.Close() }()

		for _, f := range zr.File {
			lower := strings.ToLower(f.Name)
			if strings.HasSuffix(lower, ".csv") || strings.HasSuffix(lower, ".tsv") {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				comma := ','
				if strings.HasSuffix(lower, ".tsv") {
					comma = '\t'
				}
				err = StreamEMAMedicinesReader(rc, comma, limit, fn)
				_ = rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .csv or .tsv entry found inside %s", clean)
	}

	f, err := os.Open(clean)
	if err != nil {
		return fmt.Errorf("open ema file %s: %w", clean, err)
	}
	defer func() { _ = f.Close() }()

	comma := ','
	if strings.HasSuffix(strings.ToLower(clean), ".tsv") {
		comma = '\t'
	}
	return StreamEMAMedicinesReader(f, comma, limit, fn)
}

// StreamEMAMedicinesReader streams EMA EPAR CSV/TSV rows using header-based column lookup.
func StreamEMAMedicinesReader(r io.Reader, comma rune, limit int, fn func(EMAMedicineRecord) error) error {
	cr := csv.NewReader(r)
	cr.Comma = comma
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	header, err := cr.Read()
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read ema header: %w", err)
	}

	cols := make(map[string]int, len(header))
	for i, h := range header {
		norm := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		cols[norm] = i
	}

	nameCol := firstExistingCol(cols, "MEDICINE NAME", "PRODUCT NAME", "NAME")
	subCol := firstExistingCol(cols, "ACTIVE SUBSTANCE", "INTERNATIONAL NON-PROPRIETARY NAME (INN) / COMMON NAME", "INN")
	if nameCol < 0 || subCol < 0 {
		return fmt.Errorf("ema header missing required medicine name or active substance column")
	}

	catCol := firstExistingCol(cols, "CATEGORY", "MEDICINE CATEGORY")
	numCol := firstExistingCol(cols, "PRODUCT NUMBER", "EMA PRODUCT NUMBER", "PRODUCT_NUMBER")
	statusCol := firstExistingCol(cols, "AUTHORISATION STATUS", "AUTHORIZATION STATUS", "STATUS")
	atcCol := firstExistingCol(cols, "ATC CODE", "ATC_CODE")
	holderCol := firstExistingCol(cols, "MARKETING AUTHORISATION HOLDER", "MARKETING AUTHORIZATION HOLDER", "MAH")
	formCol := firstExistingCol(cols, "PHARMACEUTICAL FORM", "DOSAGE FORM")
	routeCol := firstExistingCol(cols, "ROUTE OF ADMINISTRATION", "ROUTE")
	strCol := firstExistingCol(cols, "STRENGTH")

	count := 0
	for {
		if limit > 0 && count >= limit {
			return nil
		}
		row, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read ema row #%d: %w", count+1, err)
		}

		// Filter to human medicines when Category column is present.
		if catCol >= 0 {
			cat := colVal(row, catCol)
			if cat != "" && !strings.EqualFold(cat, "Human") {
				continue
			}
		}

		medName := colVal(row, nameCol)
		subs := splitEMASubstances(colVal(row, subCol))
		if medName == "" || len(subs) == 0 {
			continue
		}

		rec := EMAMedicineRecord{
			ProductNumber:    colVal(row, numCol),
			MedicineName:     medName,
			ActiveSubstances: subs,
			Strength:         colVal(row, strCol),
			DosageForm:       colVal(row, formCol),
			Route:            colVal(row, routeCol),
			ATCCode:          strings.ToUpper(colVal(row, atcCol)),
			HolderName:       colVal(row, holderCol),
			MarketingStatus:  mapEMAStatus(colVal(row, statusCol)),
		}
		if err := fn(rec); err != nil {
			return err
		}
		count++
	}
}

// splitEMASubstances splits multi-ingredient EMA substance lists (e.g. "amoxicillin / clavulanic acid").
func splitEMASubstances(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	replacer := strings.NewReplacer(";", "|", "/", "|")
	parts := strings.Split(replacer.Replace(s), "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// mapEMAStatus converts EMA authorisation status text into RxGuard marketing_status values.
func mapEMAStatus(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "withdrawn"), strings.Contains(lower, "revoked"):
		return "withdrawn"
	case strings.Contains(lower, "refused"), strings.Contains(lower, "suspended"):
		return "discontinued"
	default:
		return "active"
	}
}
