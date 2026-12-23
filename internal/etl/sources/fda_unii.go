package sources

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type FDAUNIIRecord struct {
	UNII             string
	PreferredTerm    string
	CASNumber        string
	InChIKey         string
	MolecularFormula string
	SubstanceType    string
}

// StreamFDAUNII streams tab-delimited FDA SRS UNII records from a .txt/.tsv or .zip archive.
func StreamFDAUNII(path string, limit int, fn func(FDAUNIIRecord) error) error {
	clean := filepath.Clean(path)
	if strings.HasSuffix(strings.ToLower(clean), ".zip") {
		zr, err := zip.OpenReader(clean)
		if err != nil {
			return fmt.Errorf("open fda unii zip %s: %w", clean, err)
		}
		defer func() { _ = zr.Close() }()

		for _, f := range zr.File {
			lower := strings.ToLower(f.Name)
			if strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".tsv") {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("open zip entry %s: %w", f.Name, err)
				}
				err = StreamFDAUNIIReader(rc, limit, fn)
				_ = rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .txt or .tsv entry found inside %s", clean)
	}

	f, err := os.Open(clean)
	if err != nil {
		return fmt.Errorf("open fda unii file %s: %w", clean, err)
	}
	defer func() { _ = f.Close() }()
	return StreamFDAUNIIReader(f, limit, fn)
}

// StreamFDAUNIIReader parses tab-delimited FDA SRS UNII records using header column resolution.
func StreamFDAUNIIReader(r io.Reader, limit int, fn func(FDAUNIIRecord) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)

	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return nil
	}
	header := strings.Split(strings.TrimPrefix(sc.Text(), "\uFEFF"), "\t")
	colIdx := make(map[string]int, len(header))
	for i, h := range header {
		colIdx[strings.ToUpper(strings.TrimSpace(h))] = i
	}

	uniiCol, hasUNII := colIdx["UNII"]
	if !hasUNII {
		return fmt.Errorf("fda unii header missing required UNII column")
	}

	ptCol := firstExistingCol(colIdx, "PT", "DISPLAY NAME", "DISPLAY_NAME", "NAME")
	casCol := firstExistingCol(colIdx, "RN", "CAS", "CAS_NUMBER")
	inchiCol := firstExistingCol(colIdx, "INCHIKEY", "INCHI_KEY")
	mfCol := firstExistingCol(colIdx, "MF", "MOLECULAR_FORMULA")
	typeCol := firstExistingCol(colIdx, "UNII_TYPE", "ING_TYPE", "SUBSTANCE_TYPE")

	count := 0
	for sc.Scan() {
		if limit > 0 && count >= limit {
			return nil
		}
		fields := strings.Split(sc.Text(), "\t")
		unii := strings.ToUpper(colVal(fields, uniiCol))
		pt := colVal(fields, ptCol)
		if unii == "" || pt == "" {
			continue
		}
		rec := FDAUNIIRecord{
			UNII:             unii,
			PreferredTerm:    pt,
			CASNumber:        colVal(fields, casCol),
			InChIKey:         colVal(fields, inchiCol),
			MolecularFormula: colVal(fields, mfCol),
			SubstanceType:    mapUNIISubstanceType(colVal(fields, typeCol)),
		}
		if err := fn(rec); err != nil {
			return err
		}
		count++
	}
	return sc.Err()
}

func firstExistingCol(cols map[string]int, names ...string) int {
	for _, n := range names {
		if idx, ok := cols[n]; ok {
			return idx
		}
	}
	return -1
}

func colVal(fields []string, idx int) string {
	if idx < 0 || idx >= len(fields) {
		return ""
	}
	return strings.TrimSpace(fields[idx])
}

func mapUNIISubstanceType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "protein", "structurally diverse", "nucleic acid", "biologic":
		return "biologic"
	case "mixture", "combination_component":
		return "combination_component"
	default:
		return "moiety"
	}
}
