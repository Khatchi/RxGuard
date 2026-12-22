package fhir

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

func TestBuildMedicationKnowledge_CombinationAndMultiCountrySynonyms(t *testing.T) {
	id := uuid.New()
	detail := &app.DrugDetail{
		DatasetVersion: "2026.12.22-seed-v1",
		ClinicalDrugID: id,
		RxCUI:          "617296",
		CanonicalName:  "amoxicillin 875 mg / clavulanate 125 mg Oral Tablet",
		DosageForm:     "Oral Tablet",
		Route:          "ORAL",
		IsCombination:  true,
		Ingredients: []app.DrugIngredientDetail{
			{UNII: "804826J2HU", DisplayName: "Amoxicillin", NumeratorValue: decimal.NewFromInt(875), NumeratorUCUM: "mg", DenominatorValue: decimal.NewFromInt(1), DenominatorUCUM: "1"},
			{UNII: "23521W1S24", DisplayName: "Clavulanic Acid", NumeratorValue: decimal.NewFromInt(125), NumeratorUCUM: "mg", DenominatorValue: decimal.NewFromInt(1), DenominatorUCUM: "1"},
		},
		Products: []app.ProductDetail{
			{CountryCode: "US", BrandName: "Augmentin"},
			{CountryCode: "CA", BrandName: "Clavulin-875"},
		},
	}

	mk := BuildMedicationKnowledge(detail)
	if mk.ResourceType != "MedicationKnowledge" || mk.ID != id.String() {
		t.Fatalf("unexpected header fields: %+v", mk)
	}
	if len(mk.Code.Coding) != 1 || mk.Code.Coding[0].System != SystemRxNorm || mk.Code.Coding[0].Code != "617296" {
		t.Fatalf("unexpected RxNorm coding: %+v", mk.Code)
	}
	if len(mk.Ingredient) != 2 {
		t.Fatalf("expected 2 combination ingredients, got %d", len(mk.Ingredient))
	}
	if mk.Ingredient[0].Strength.Numerator.System != SystemUCUM || mk.Ingredient[0].Strength.Numerator.Code != "mg" {
		t.Fatalf("expected UCUM strength coding, got %+v", mk.Ingredient[0].Strength)
	}
	if len(mk.Synonym) != 2 || mk.Synonym[0] != "Augmentin" || mk.Synonym[1] != "Clavulin-875" {
		t.Fatalf("expected sorted US/CA brand synonyms, got %v", mk.Synonym)
	}
}

func TestWriteOperationOutcome(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteOperationOutcome(rec, http.StatusNotFound, "not-found", "MedicationKnowledge not found")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if rec.Header().Get("Content-Type") != ContentTypeFHIR {
		t.Fatalf("Content-Type = %q, want %q", rec.Header().Get("Content-Type"), ContentTypeFHIR)
	}
	var oo OperationOutcome
	if err := json.Unmarshal(rec.Body.Bytes(), &oo); err != nil || oo.ResourceType != "OperationOutcome" || len(oo.Issue) != 1 {
		t.Fatalf("invalid OperationOutcome body: %s", rec.Body.String())
	}
}
