package sources

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadDPDBulk_ZipAndHumanFilter verifies Health Canada DPD bulk parsing and Human class filtering.
func TestLoadDPDBulk_ZipAndHumanFilter(t *testing.T) {
	zf, err := os.CreateTemp(t.TempDir(), "dpd-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)

	files := map[string]string{
		"drug.txt":   "1001,Schedule F,Human,02230711,LIPITOR,10MG,N,123,1,2024-01-01,001\n1002,Schedule F,Veterinary,09999999,VETMED,,N,124,1,2024-01-01,002\n",
		"ingred.txt": "1001,500,ATORVASTATIN CALCIUM,N,10,MG,,1,,TAB,\n",
		"form.txt":   "1001,10,TABLET\n",
		"route.txt":  "1001,20,ORAL\n",
		"comp.txt":   "1001,M,99,PFIZER CANADA ULC\n",
		"status.txt": "1001,Y,MARKETED,2020-01-01\n",
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	prods, err := LoadDPDBulk(zf.Name(), 0)
	if err != nil {
		t.Fatalf("LoadDPDBulk error: %v", err)
	}
	if len(prods) != 1 {
		t.Fatalf("expected 1 human product, got %d: %+v", len(prods), prods)
	}
	p := prods[0]
	if p.DIN != "02230711" || p.BrandName != "LIPITOR" || p.DosageForm != "TABLET" || p.Route != "ORAL" || p.ManufacturerName != "PFIZER CANADA ULC" {
		t.Fatalf("unexpected DPD product: %+v", p)
	}
	if len(p.Ingredients) != 1 || p.Ingredients[0].FormattedStrength != "10 MG/1 TAB" {
		t.Fatalf("unexpected DPD ingredients: %+v", p.Ingredients)
	}
}

// TestLoadNHSDMD_Directory verifies UK NHS dm+d XML parsing across ingredient, VMP, AMP, and AMPP files.
func TestLoadNHSDMD_Directory(t *testing.T) {
	dir := t.TempDir()
	writeXML := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeXML("f_ingredient2_001.xml", `<INGREDIENT_SUBSTANCES><ING><ISID>373444002</ISID><NM>Atorvastatin calcium</NM></ING></INGREDIENT_SUBSTANCES>`)
	writeXML("f_vmp2_001.xml", `<VIRTUAL_MED_PRODUCTS>
		<VMPS><VMP><VPID>322213003</VPID><NM>Atorvastatin 10mg tablets</NM></VMP></VMPS>
		<VIRTUAL_PRODUCT_INGREDIENT><VPI><VPID>322213003</VPID><ISID>373444002</ISID><STRNT_NMRTR_VAL>10</STRNT_NMRTR_VAL><STRNT_NMRTR_UOMCD>258684004</STRNT_NMRTR_UOMCD></VPI></VIRTUAL_PRODUCT_INGREDIENT>
		<DRUG_FORM><DFORM><VPID>322213003</VPID><DESC>Tablet</DESC></DFORM></DRUG_FORM>
		<DRUG_ROUTE><DROUTE><VPID>322213003</VPID><DESC>Oral</DESC></DROUTE></DRUG_ROUTE>
	</VIRTUAL_MED_PRODUCTS>`)
	writeXML("f_amp2_001.xml", `<ACTUAL_MEDICINAL_PRODUCTS><AMPS><AMP><APID>3299911000001105</APID><VPID>322213003</VPID><NM>Lipitor 10mg tablets</NM><SUPP>Pfizer Ltd</SUPP></AMP></AMPS></ACTUAL_MEDICINAL_PRODUCTS>`)
	writeXML("f_ampp2_001.xml", `<ACTUAL_MEDICINAL_PROD_PACKS><AMPPS><AMPP><APPID>3299921000001100</APPID><APID>3299911000001105</APID><NM>Lipitor 10mg tablets 28 tablet</NM></AMPP></AMPPS></ACTUAL_MEDICINAL_PROD_PACKS>`)

	prods, err := LoadNHSDMD(dir, 0)
	if err != nil {
		t.Fatalf("LoadNHSDMD error: %v", err)
	}
	if len(prods) != 1 {
		t.Fatalf("expected 1 dm+d product, got %d", len(prods))
	}
	p := prods[0]
	if p.VPID != "322213003" || p.BrandName != "Lipitor 10mg tablets" || len(p.Packs) != 1 || p.Packs[0].APPID != "3299921000001100" {
		t.Fatalf("unexpected dm+d product: %+v", p)
	}
	if len(p.Ingredients) != 1 || p.Ingredients[0].Name != "Atorvastatin calcium" || p.Ingredients[0].FormattedStrength != "10 mg/1" {
		t.Fatalf("unexpected dm+d ingredients: %+v", p.Ingredients)
	}
}

// TestStreamEMAMedicinesReader verifies EMA CSV parsing, human category filtering, and multi-ingredient splitting.
func TestStreamEMAMedicinesReader(t *testing.T) {
	csvData := strings.Join([]string{
		"Category,Medicine name,Active substance,Product number,Authorisation status,ATC code,Marketing authorisation holder,Pharmaceutical form,Route of administration,Strength",
		"Human,Sortis,atorvastatin calcium,EMEA/H/C/000123,Authorised,C10AA05,Viatris Healthcare,Film-coated tablet,Oral use,10 mg/1",
		"Veterinary,VetDrug,ivermectin,EMEA/V/C/000999,Authorised,QP54AA01,VetCorp,Solution,Oral,10 mg/mL",
		"Human,OldMed,amoxicillin / clavulanic acid,EMEA/H/C/000456,Withdrawn,J01CR02,Example Pharma,Tablet,Oral,875 mg/1",
	}, "\n")

	var out []EMAMedicineRecord
	if err := StreamEMAMedicinesReader(strings.NewReader(csvData), ',', 0, func(r EMAMedicineRecord) error {
		out = append(out, r)
		return nil
	}); err != nil {
		t.Fatalf("StreamEMAMedicinesReader error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 human EMA records, got %d: %+v", len(out), out)
	}
	if out[0].MedicineName != "Sortis" || out[0].ATCCode != "C10AA05" || out[0].MarketingStatus != "active" {
		t.Fatalf("unexpected first EMA record: %+v", out[0])
	}
	if len(out[1].ActiveSubstances) != 2 || out[1].MarketingStatus != "withdrawn" {
		t.Fatalf("unexpected second EMA record: %+v", out[1])
	}
}
