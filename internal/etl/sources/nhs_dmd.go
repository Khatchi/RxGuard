package sources

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// NHSDMDIngredient represents one virtual product active ingredient (VPI) from UK dm+d XML.
type NHSDMDIngredient struct {
	ISID              string
	Name              string
	FormattedStrength string
}

// NHSDMDPack represents an Actual Medicinal Product Pack (AMPP) carrying a SNOMED CT UK pack ID.
type NHSDMDPack struct {
	APPID       string
	Description string
}

// NHSDMDProduct joins UK NHS dm+d VMP (virtual clinical drug), AMP (brand/generic), and AMPP packs.
type NHSDMDProduct struct {
	VPID             string
	APID             string
	CanonicalName    string
	BrandName        string
	ManufacturerName string
	DosageForm       string
	Route            string
	Ingredients      []NHSDMDIngredient
	Packs            []NHSDMDPack
}

type dmdIngredientFile struct {
	Ingredients []struct {
		ISID string `xml:"ISID"`
		NM   string `xml:"NM"`
	} `xml:"ING"`
}

type dmdVMPFile struct {
	VMPs []struct {
		VPID string `xml:"VPID"`
		NM   string `xml:"NM"`
	} `xml:"VMPS>VMP"`
	VPIs []struct {
		VPID        string `xml:"VPID"`
		ISID        string `xml:"ISID"`
		Name        string `xml:"NM"`
		NumVal      string `xml:"STRNT_NMRTR_VAL"`
		NumUnit     string `xml:"STRNT_NMRTR_UOMCD"`
		NumUnitName string `xml:"STRNT_NMRTR_UOM"`
		DenVal      string `xml:"STRNT_DNMTR_VAL"`
		DenUnit     string `xml:"STRNT_DNMTR_UOMCD"`
		DenUnitName string `xml:"STRNT_DNMTR_UOM"`
	} `xml:"VIRTUAL_PRODUCT_INGREDIENT>VPI"`
	DForms []struct {
		VPID string `xml:"VPID"`
		Form string `xml:"CD"`
		Name string `xml:"DESC"`
	} `xml:"DRUG_FORM>DFORM"`
	DRoutes []struct {
		VPID  string `xml:"VPID"`
		Route string `xml:"CD"`
		Name  string `xml:"DESC"`
	} `xml:"DRUG_ROUTE>DROUTE"`
}

type dmdAMPFile struct {
	AMPs []struct {
		APID string `xml:"APID"`
		VPID string `xml:"VPID"`
		NM   string `xml:"NM"`
		DESC string `xml:"DESC"`
		SUPP string `xml:"SUPP"`
	} `xml:"AMPS>AMP"`
}

type dmdAMPPFile struct {
	AMPPs []struct {
		APPID string `xml:"APPID"`
		APID  string `xml:"APID"`
		NM    string `xml:"NM"`
	} `xml:"AMPPS>AMPP"`
}

// LoadNHSDMD parses UK NHS dm+d XML files (ingredient, vmp, amp, ampp) from either a directory
// or a zip archive and joins them into canonical NHSDMDProduct records.
func LoadNHSDMD(path string, limit int) ([]NHSDMDProduct, error) {
	clean := filepath.Clean(path)
	files, cleanup, err := openDMDXMLFiles(clean)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	vmpReader, ok := files["vmp"]
	if !ok {
		return nil, fmt.Errorf("nhs dm+d extract missing VMP XML file in %s", clean)
	}

	// 1. Optional ingredient dictionary (ISID -> ingredient name).
	ingNameByISID := map[string]string{}
	if r, ok := files["ingredient"]; ok {
		var doc dmdIngredientFile
		if err := xml.NewDecoder(r).Decode(&doc); err != nil {
			return nil, fmt.Errorf("decode dm+d ingredient xml: %w", err)
		}
		for _, ing := range doc.Ingredients {
			if id := strings.TrimSpace(ing.ISID); id != "" {
				ingNameByISID[id] = strings.TrimSpace(ing.NM)
			}
		}
	}

	// 2. Decode VMPs, VPIs (ingredients), dosage forms, and routes.
	var vmpDoc dmdVMPFile
	if err := xml.NewDecoder(vmpReader).Decode(&vmpDoc); err != nil {
		return nil, fmt.Errorf("decode dm+d vmp xml: %w", err)
	}

	type vmpInfo struct {
		vpid        string
		name        string
		form        string
		route       string
		ingredients []NHSDMDIngredient
	}
	vmps := make(map[string]*vmpInfo, len(vmpDoc.VMPs))
	for _, v := range vmpDoc.VMPs {
		vpid := strings.TrimSpace(v.VPID)
		if vpid == "" {
			continue
		}
		vmps[vpid] = &vmpInfo{
			vpid:  vpid,
			name:  strings.TrimSpace(v.NM),
			form:  inferFormFromDMDName(v.NM),
			route: inferRouteFromDMDName(v.NM),
		}
	}
	for _, df := range vmpDoc.DForms {
		if v, ok := vmps[strings.TrimSpace(df.VPID)]; ok && strings.TrimSpace(df.Name) != "" {
			v.form = strings.TrimSpace(df.Name)
		}
	}
	for _, dr := range vmpDoc.DRoutes {
		if v, ok := vmps[strings.TrimSpace(dr.VPID)]; ok && strings.TrimSpace(dr.Name) != "" {
			v.route = strings.TrimSpace(dr.Name)
		}
	}
	for _, vpi := range vmpDoc.VPIs {
		v, ok := vmps[strings.TrimSpace(vpi.VPID)]
		if !ok {
			continue
		}
		name := strings.TrimSpace(vpi.Name)
		if name == "" {
			name = ingNameByISID[strings.TrimSpace(vpi.ISID)]
		}
		numUnit := firstNonEmpty(vpi.NumUnitName, mapDMDUnitCode(vpi.NumUnit))
		denUnit := firstNonEmpty(vpi.DenUnitName, mapDMDUnitCode(vpi.DenUnit))
		v.ingredients = append(v.ingredients, NHSDMDIngredient{
			ISID:              strings.TrimSpace(vpi.ISID),
			Name:              name,
			FormattedStrength: formatDPDStrength(strings.TrimSpace(vpi.NumVal), numUnit, strings.TrimSpace(vpi.DenVal), denUnit),
		})
	}

	// 3. Decode AMPP packs keyed by APID.
	packsByAPID := map[string][]NHSDMDPack{}
	if r, ok := files["ampp"]; ok {
		var amppDoc dmdAMPPFile
		if err := xml.NewDecoder(r).Decode(&amppDoc); err != nil {
			return nil, fmt.Errorf("decode dm+d ampp xml: %w", err)
		}
		for _, p := range amppDoc.AMPPs {
			apid := strings.TrimSpace(p.APID)
			appid := strings.TrimSpace(p.APPID)
			if apid == "" || appid == "" {
				continue
			}
			packsByAPID[apid] = append(packsByAPID[apid], NHSDMDPack{
				APPID:       appid,
				Description: strings.TrimSpace(p.NM),
			})
		}
	}

	// 4. Join AMPs onto VMPs and AMPPs.
	out := make([]NHSDMDProduct, 0)
	if r, ok := files["amp"]; ok {
		var ampDoc dmdAMPFile
		if err := xml.NewDecoder(r).Decode(&ampDoc); err != nil {
			return nil, fmt.Errorf("decode dm+d amp xml: %w", err)
		}
		for _, a := range ampDoc.AMPs {
			if limit > 0 && len(out) >= limit {
				break
			}
			v, ok := vmps[strings.TrimSpace(a.VPID)]
			if !ok {
				continue
			}
			apid := strings.TrimSpace(a.APID)
			out = append(out, NHSDMDProduct{
				VPID:             v.vpid,
				APID:             apid,
				CanonicalName:    v.name,
				BrandName:        firstNonEmpty(strings.TrimSpace(a.NM), v.name),
				ManufacturerName: strings.TrimSpace(a.SUPP),
				DosageForm:       v.form,
				Route:            v.route,
				Ingredients:      v.ingredients,
				Packs:            packsByAPID[apid],
			})
		}
	}
	return out, nil
}

// openDMDXMLFiles locates ingredient/vmp/amp/ampp XML members inside a zip archive or directory.
func openDMDXMLFiles(path string) (map[string]io.Reader, func(), error) {
	readers := map[string]io.Reader{}
	var closers []io.Closer
	cleanup := func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}

	classify := func(name string) string {
		lower := strings.ToLower(filepath.Base(name))
		if !strings.HasSuffix(lower, ".xml") {
			return ""
		}
		switch {
		case strings.Contains(lower, "ingredient"):
			return "ingredient"
		case strings.Contains(lower, "ampp"):
			return "ampp"
		case strings.Contains(lower, "amp"):
			return "amp"
		case strings.Contains(lower, "vmp"):
			return "vmp"
		default:
			return ""
		}
	}

	if strings.HasSuffix(strings.ToLower(path), ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return nil, cleanup, fmt.Errorf("open dm+d zip %s: %w", path, err)
		}
		closers = append(closers, zr)
		for _, f := range zr.File {
			kind := classify(f.Name)
			if kind == "" {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("open zip entry %s: %w", f.Name, err)
			}
			closers = append(closers, rc)
			readers[kind] = rc
		}
		return readers, cleanup, nil
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, cleanup, fmt.Errorf("read dm+d dir %s: %w", path, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		kind := classify(entry.Name())
		if kind == "" {
			continue
		}
		full := filepath.Join(path, entry.Name())
		f, err := os.Open(filepath.Clean(full))
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("open %s: %w", full, err)
		}
		closers = append(closers, f)
		readers[kind] = f
	}
	return readers, cleanup, nil
}

// mapDMDUnitCode maps common SNOMED CT UK dm+d unit-of-measure codes to UCUM strings.
func mapDMDUnitCode(code string) string {
	switch strings.TrimSpace(code) {
	case "258684004":
		return "mg"
	case "258685003":
		return "ug"
	case "258682000":
		return "g"
	case "258773002":
		return "mL"
	case "258770004":
		return "L"
	default:
		return strings.TrimSpace(code)
	}
}

// inferFormFromDMDName extracts a coarse dosage form from a VMP display name when <DFORM> is absent.
func inferFormFromDMDName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "tablet"):
		return "Tablet"
	case strings.Contains(lower, "capsule"):
		return "Capsule"
	case strings.Contains(lower, "solution"):
		return "Solution"
	case strings.Contains(lower, "suspension"):
		return "Suspension"
	case strings.Contains(lower, "cream"):
		return "Cream"
	case strings.Contains(lower, "gel"):
		return "Gel"
	default:
		return "Unknown"
	}
}

// inferRouteFromDMDName infers route from a VMP display name when <DROUTE> is omitted.
func inferRouteFromDMDName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "tablet"), strings.Contains(lower, "capsule"), strings.Contains(lower, "oral"):
		return "ORAL"
	case strings.Contains(lower, "intravenous"), strings.Contains(lower, "infusion"):
		return "INTRAVENOUS"
	case strings.Contains(lower, "cream"), strings.Contains(lower, "gel"), strings.Contains(lower, "ointment"), strings.Contains(lower, "topical"):
		return "TOPICAL"
	default:
		return "UNKNOWN"
	}
}

// firstNonEmpty returns the first non-empty trimmed string from vals.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
