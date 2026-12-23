package sources

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Public non-restricted RxNorm Source Abbreviations (SABs) safe for commercial & open-source use.
// Proprietary restricted SABs (FDB, MMSL, MDDB, SNOMEDCT_US, etc.) are strictly excluded.
var allowedRxNormSABs = map[string]bool{
	"RXNORM": true,
	"ATC":    true,
	"MTHSPL": true,
}

type RxNormConcept struct {
	RxCUI string
	SAB   string
	TTY   string
	Code  string
	Str   string
}

// StreamRxNormCONSO streams pipe-delimited RXNCONSO.RRF rows filtered strictly to public non-restricted SABs.
func StreamRxNormCONSO(path string, limit int, fn func(RxNormConcept) error) error {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("open RXNCONSO.RRF %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return StreamRxNormCONSOReader(f, limit, fn)
}

func StreamRxNormCONSOReader(r io.Reader, limit int, fn func(RxNormConcept) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)

	count := 0
	for sc.Scan() {
		if limit > 0 && count >= limit {
			return nil
		}
		// Standard RXNCONSO.RRF layout (18+ pipe-delimited fields):
		// 0:RXCUI, 1:LAT, ..., 11:SAB, 12:TTY, 13:CODE, 14:STR, ..., 16:SUPPRESS
		fields := strings.Split(sc.Text(), "|")
		if len(fields) < 17 {
			continue
		}
		if fields[1] != "ENG" {
			continue
		}
		sab := fields[11]
		if !allowedRxNormSABs[sab] {
			continue
		}
		if fields[16] != "N" {
			continue
		}
		tty := fields[12]
		switch tty {
		case "SCD", "SBD", "IN", "PIN", "MIN", "PT":
		default:
			if sab != "ATC" {
				continue
			}
		}

		c := RxNormConcept{
			RxCUI: strings.TrimSpace(fields[0]),
			SAB:   sab,
			TTY:   tty,
			Code:  strings.TrimSpace(fields[13]),
			Str:   strings.TrimSpace(fields[14]),
		}
		if c.RxCUI == "" || c.Str == "" {
			continue
		}
		if err := fn(c); err != nil {
			return err
		}
		count++
	}
	return sc.Err()
}
