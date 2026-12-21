package terminology

import (
	"fmt"
	"strings"
)

// NormalizeNDC converts hyphenated 10-digit (4-4-2, 5-3-2, 5-4-1) or 11-digit NDCs
// into canonical 11-digit HIPAA 5-4-2 format (digits only, no hyphens).
func NormalizeNDC(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty NDC")
	}

	if !strings.Contains(s, "-") {
		if len(s) == 11 && isAllDigits(s) {
			return s, nil
		}
		return "", fmt.Errorf("unhyphenated NDC %q must be 11 digits", raw)
	}

	parts := strings.Split(s, "-")
	if len(parts) != 3 {
		return "", fmt.Errorf("invalid NDC segment count in %q", raw)
	}
	for _, p := range parts {
		if !isAllDigits(p) || p == "" {
			return "", fmt.Errorf("non-numeric NDC segment in %q", raw)
		}
	}

	seg1, seg2, seg3 := parts[0], parts[1], parts[2]
	switch {
	case len(seg1) == 5 && len(seg2) == 4 && len(seg3) == 2:
		return seg1 + seg2 + seg3, nil
	case len(seg1) == 4 && len(seg2) == 4 && len(seg3) == 2:
		return "0" + seg1 + seg2 + seg3, nil
	case len(seg1) == 5 && len(seg2) == 3 && len(seg3) == 2:
		return seg1 + "0" + seg2 + seg3, nil
	case len(seg1) == 5 && len(seg2) == 4 && len(seg3) == 1:
		return seg1 + seg2 + "0" + seg3, nil
	default:
		return "", fmt.Errorf("unsupported NDC format %q (expected 4-4-2, 5-3-2, 5-4-1, or 5-4-2)", raw)
	}
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
