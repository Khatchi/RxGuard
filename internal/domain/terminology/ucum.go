package terminology

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

type Strength struct {
	NumeratorValue   decimal.Decimal
	NumeratorUCUM    string
	DenominatorValue decimal.Decimal
	DenominatorUCUM  string
}

var (
	minNumeric14_6 = decimal.RequireFromString("0.000001")
	maxNumeric14_6 = decimal.RequireFromString("99999999.999999")
)

// ParseStrength parses messy regulatory strength strings (e.g. "500 mg/1", "250 mg/5 mL",
// "25 mcg/1", "0.5 %", "1000 [iU]/mL") into canonical UCUM numerator/denominator pairs.
func ParseStrength(raw string) (Strength, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Strength{}, fmt.Errorf("empty strength")
	}

	numPart := s
	denPart := ""
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		numPart = strings.TrimSpace(s[:idx])
		denPart = strings.TrimSpace(s[idx+1:])
	}

	numVal, numUnitRaw, err := splitValueAndUnit(numPart)
	if err != nil {
		return Strength{}, fmt.Errorf("invalid strength numerator %q: %w", raw, err)
	}
	numVal = numVal.Round(6)
	if numVal.LessThan(minNumeric14_6) || numVal.GreaterThan(maxNumeric14_6) {
		return Strength{}, fmt.Errorf("strength numerator out of range in %q", raw)
	}
	numUCUM := NormalizeUCUMUnit(numUnitRaw)
	if numUCUM == "" {
		return Strength{}, fmt.Errorf("missing strength unit in %q", raw)
	}

	denVal := decimal.NewFromInt(1)
	denUCUM := "1"
	if denPart != "" {
		dv, duRaw, err := parseDenominator(denPart)
		if err != nil {
			return Strength{}, fmt.Errorf("invalid strength denominator %q: %w", raw, err)
		}
		dv = dv.Round(6)
		if dv.LessThan(minNumeric14_6) || dv.GreaterThan(maxNumeric14_6) {
			return Strength{}, fmt.Errorf("strength denominator out of range in %q", raw)
		}
		denVal = dv
		denUCUM = duRaw
	}

	return Strength{
		NumeratorValue:   numVal,
		NumeratorUCUM:    numUCUM,
		DenominatorValue: denVal,
		DenominatorUCUM:  denUCUM,
	}, nil
}

func splitValueAndUnit(part string) (decimal.Decimal, string, error) {
	p := strings.TrimSpace(part)
	if p == "" {
		return decimal.Zero, "", fmt.Errorf("empty token")
	}

	// Scan numeric prefix (digits, optional decimal point, optional leading sign).
	i := 0
	for i < len(p) {
		ch := p[i]
		if (ch >= '0' && ch <= '9') || ch == '.' || (i == 0 && (ch == '+' || ch == '-')) {
			i++
			continue
		}
		break
	}
	if i == 0 {
		return decimal.Zero, "", fmt.Errorf("missing numeric value in %q", part)
	}
	val, err := decimal.NewFromString(p[:i])
	if err != nil {
		return decimal.Zero, "", err
	}
	unit := strings.TrimSpace(p[i:])
	return val, unit, nil
}

func parseDenominator(part string) (decimal.Decimal, string, error) {
	p := strings.TrimSpace(part)
	if p == "" || p == "1" {
		return decimal.NewFromInt(1), "1", nil
	}
	// Pure unit denominator like "mL" or "g" implies 1 <unit>.
	first := p[0]
	if (first < '0' || first > '9') && first != '.' {
		u := NormalizeUCUMUnit(p)
		if u == "" {
			u = "1"
		}
		return decimal.NewFromInt(1), u, nil
	}

	val, unitRaw, err := splitValueAndUnit(p)
	if err != nil {
		return decimal.Zero, "", err
	}
	unit := NormalizeUCUMUnit(unitRaw)
	if unit == "" {
		unit = "1"
	}
	return val, unit, nil
}

// NormalizeUCUMUnit maps common FDA/openFDA/RxNorm strength units to canonical UCUM symbols.
func NormalizeUCUMUnit(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	// Strip parenthetical annotations sometimes present in openFDA (e.g., "mg (as base)").
	if idx := strings.IndexByte(u, '('); idx >= 0 {
		u = strings.TrimSpace(u[:idx])
	}
	lower := strings.ToLower(u)
	switch lower {
	case "mg", "milligram", "milligrams":
		return "mg"
	case "g", "gm", "gram", "grams":
		return "g"
	case "kg", "kilogram", "kilograms":
		return "kg"
	case "ug", "mcg", "µg", "μg", "microgram", "micrograms":
		return "ug"
	case "ng", "nanogram", "nanograms":
		return "ng"
	case "ml", "milliliter", "milliliters", "cc":
		return "mL"
	case "l", "liter", "liters":
		return "L"
	case "ul", "mcl", "µl", "μl":
		return "uL"
	case "%", "pct", "percent":
		return "%"
	case "meq", "milliequivalent", "milliequivalents":
		return "meq"
	case "mmol", "millimole", "millimoles":
		return "mmol"
	case "mol":
		return "mol"
	case "iu", "[iu]", "i.u.", "unit", "units", "unt", "u", "[usp'u]", "usp'u":
		return "[iU]"
	case "hr", "h", "hour", "hours":
		return "h"
	case "min", "minute", "minutes":
		return "min"
	case "d", "day", "days":
		return "d"
	case "1", "ea", "each", "tab", "tablet", "tablets", "cap", "capsule", "capsules",
		"act", "actuat", "actuation", "spray", "puff", "drop", "patch", "vial", "kit",
		"packet", "sachet", "suppository", "lozenge", "film", "dose", "piece", "bottle", "syringe":
		return "1"
	default:
		return u
	}
}

// NormalizeRoute standardizes FDA/RxNorm route strings into canonical RxGuard uppercase tokens.
func NormalizeRoute(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" {
		return "UNKNOWN"
	}
	switch {
	case strings.Contains(upper, "ORAL"):
		return "ORAL"
	case strings.Contains(upper, "INTRAVENOUS"):
		return "INTRAVENOUS"
	case strings.Contains(upper, "INTRAMUSCULAR"):
		return "INTRAMUSCULAR"
	case strings.Contains(upper, "SUBCUTANEOUS"):
		return "SUBCUTANEOUS"
	case strings.Contains(upper, "TOPICAL"), strings.Contains(upper, "CUTANEOUS"):
		return "TOPICAL"
	case strings.Contains(upper, "OPHTHALMIC"):
		return "OPHTHALMIC"
	case strings.Contains(upper, "OTIC"), strings.Contains(upper, "AURICULAR"):
		return "OTIC"
	case strings.Contains(upper, "NASAL"):
		return "NASAL"
	case strings.Contains(upper, "INHALATION"), strings.Contains(upper, "RESPIRATORY"):
		return "INHALATION"
	case strings.Contains(upper, "TRANSDERMAL"):
		return "TRANSDERMAL"
	case strings.Contains(upper, "SUBLINGUAL"):
		return "SUBLINGUAL"
	case strings.Contains(upper, "BUCCAL"):
		return "BUCCAL"
	case strings.Contains(upper, "RECTAL"):
		return "RECTAL"
	case strings.Contains(upper, "VAGINAL"):
		return "VAGINAL"
	default:
		return strings.ReplaceAll(upper, " ", "_")
	}
}

// NormalizeDosageFormFamily maps regional dosage-form strings (e.g. "TABLET, FILM COATED",
// "Film-coated tablet", "Oral tablet") to a shared coarse form family for cross-border reconciliation.
func NormalizeDosageFormFamily(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" {
		return "UNKNOWN"
	}
	switch {
	case strings.Contains(upper, "TABLET"), strings.Contains(upper, "CAPLET"):
		return "TABLET"
	case strings.Contains(upper, "CAPSULE"):
		return "CAPSULE"
	case strings.Contains(upper, "SUSPENSION"):
		return "SUSPENSION"
	case strings.Contains(upper, "SOLUTION"), strings.Contains(upper, "ELIXIR"), strings.Contains(upper, "SYRUP"):
		return "SOLUTION"
	case strings.Contains(upper, "INJECT"), strings.Contains(upper, "INFUSION"), strings.Contains(upper, "POWDER FOR"):
		return "INJECTION"
	case strings.Contains(upper, "CREAM"):
		return "CREAM"
	case strings.Contains(upper, "OINTMENT"):
		return "OINTMENT"
	case strings.Contains(upper, "GEL"):
		return "GEL"
	case strings.Contains(upper, "PATCH"):
		return "PATCH"
	case strings.Contains(upper, "INHAL"), strings.Contains(upper, "AEROSOL"):
		return "INHALER"
	case strings.Contains(upper, "SPRAY"):
		return "SPRAY"
	case strings.Contains(upper, "SUPPOSITORY"):
		return "SUPPOSITORY"
	case strings.Contains(upper, "DROPS"):
		return "DROPS"
	case strings.Contains(upper, "POWDER"):
		return "POWDER"
	default:
		return strings.ReplaceAll(upper, " ", "_")
	}
}
