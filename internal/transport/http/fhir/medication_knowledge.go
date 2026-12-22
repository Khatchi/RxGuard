package fhir

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/shopspring/decimal"
)

const (
	ContentTypeFHIR = "application/fhir+json; charset=utf-8"
	SystemRxNorm    = "http://www.nlm.nih.gov/research/umls/rxnorm"
	SystemUNII      = "http://fdasis.nlm.nih.gov"
	SystemUCUM      = "http://unitsofmeasure.org"
)

// MedicationKnowledge is a read-only HL7 FHIR R4 MedicationKnowledge projection.
type MedicationKnowledge struct {
	ResourceType  string            `json:"resourceType"`
	ID            string            `json:"id"`
	Meta          Meta              `json:"meta"`
	Code          CodeableConcept   `json:"code"`
	Status        string            `json:"status"`
	Synonym       []string          `json:"synonym,omitempty"`
	DoseForm      *CodeableConcept  `json:"doseForm,omitempty"`
	IntendedRoute []CodeableConcept `json:"intendedRoute,omitempty"`
	Ingredient    []Ingredient      `json:"ingredient,omitempty"`
	Packaging     []Packaging       `json:"packaging,omitempty"`
}

type Meta struct {
	VersionID string `json:"versionId,omitempty"`
}

type Coding struct {
	System  string `json:"system,omitempty"`
	Code    string `json:"code,omitempty"`
	Display string `json:"display,omitempty"`
}

type CodeableConcept struct {
	Coding []Coding `json:"coding,omitempty"`
	Text   string   `json:"text,omitempty"`
}

type Ingredient struct {
	ItemCodeableConcept CodeableConcept `json:"itemCodeableConcept"`
	IsActive            bool            `json:"isActive"`
	Strength            *Ratio          `json:"strength,omitempty"`
}

type Ratio struct {
	Numerator   Quantity `json:"numerator"`
	Denominator Quantity `json:"denominator"`
}

type Quantity struct {
	Value  decimal.Decimal `json:"value"`
	Unit   string          `json:"unit"`
	System string          `json:"system"`
	Code   string          `json:"code"`
}

type Packaging struct {
	Type     *CodeableConcept `json:"type,omitempty"`
	Quantity *SimpleQuantity  `json:"quantity,omitempty"`
}

type SimpleQuantity struct {
	Unit string `json:"unit,omitempty"`
}

type OperationOutcome struct {
	ResourceType string  `json:"resourceType"`
	Issue        []Issue `json:"issue"`
}

type Issue struct {
	Severity    string `json:"severity"`
	Code        string `json:"code"`
	Diagnostics string `json:"diagnostics"`
}

// BuildMedicationKnowledge maps RxGuard's canonical DrugDetail into an HL7 FHIR R4 MedicationKnowledge resource.
func BuildMedicationKnowledge(d *app.DrugDetail) MedicationKnowledge {
	codings := []Coding{}
	if d.RxCUI != "" {
		codings = append(codings, Coding{
			System:  SystemRxNorm,
			Code:    d.RxCUI,
			Display: d.CanonicalName,
		})
	}

	mk := MedicationKnowledge{
		ResourceType: "MedicationKnowledge",
		ID:           d.ClinicalDrugID.String(),
		Meta:         Meta{VersionID: d.DatasetVersion},
		Code: CodeableConcept{
			Coding: codings,
			Text:   d.CanonicalName,
		},
		Status: "active",
		DoseForm: &CodeableConcept{
			Text: d.DosageForm,
		},
		IntendedRoute: []CodeableConcept{
			{Text: d.Route},
		},
	}

	if len(d.Ingredients) > 0 {
		mk.Ingredient = make([]Ingredient, 0, len(d.Ingredients))
		for _, ing := range d.Ingredients {
			ingCodings := []Coding{}
			if ing.UNII != "" {
				ingCodings = append(ingCodings, Coding{
					System:  SystemUNII,
					Code:    ing.UNII,
					Display: ing.DisplayName,
				})
			}
			mk.Ingredient = append(mk.Ingredient, Ingredient{
				ItemCodeableConcept: CodeableConcept{
					Coding: ingCodings,
					Text:   ing.DisplayName,
				},
				IsActive: true,
				Strength: &Ratio{
					Numerator: Quantity{
						Value:  ing.NumeratorValue,
						Unit:   ing.NumeratorUCUM,
						System: SystemUCUM,
						Code:   ing.NumeratorUCUM,
					},
					Denominator: Quantity{
						Value:  ing.DenominatorValue,
						Unit:   ing.DenominatorUCUM,
						System: SystemUCUM,
						Code:   ing.DenominatorUCUM,
					},
				},
			})
		}
	}

	synSet := map[string]struct{}{}
	for _, p := range d.Products {
		if p.BrandName != "" {
			synSet[p.BrandName] = struct{}{}
		}
		for _, pkg := range p.Packages {
			desc := pkg.RawCode
			if pkg.PackageDescription.Valid {
				desc = pkg.PackageDescription.String
			}
			mk.Packaging = append(mk.Packaging, Packaging{
				Type: &CodeableConcept{
					Coding: []Coding{{Code: pkg.PackageCode, Display: pkg.CodeSystem}},
					Text:   desc,
				},
			})
		}
	}
	if len(synSet) > 0 {
		mk.Synonym = slices.Sorted(maps.Keys(synSet))
	}

	return mk
}

// WriteOperationOutcome writes a standards-compliant FHIR R4 OperationOutcome error response.
func WriteOperationOutcome(w http.ResponseWriter, status int, code, diagnostics string) {
	w.Header().Set("Content-Type", ContentTypeFHIR)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(OperationOutcome{
		ResourceType: "OperationOutcome",
		Issue: []Issue{{
			Severity:    "error",
			Code:        code,
			Diagnostics: diagnostics,
		}},
	})
}
