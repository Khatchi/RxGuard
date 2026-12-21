package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/terminology"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

var (
	ErrNotFound         = errors.New("resource not found")
	ErrNoActiveDataset  = errors.New("no active dataset version published")
	ErrInvalidInput     = errors.New("invalid input")
)

const ClinicalDisclaimer = "Informational clinical decision support only; verify against current prescribing information and licensed clinical judgment."

type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, data []byte, ttl time.Duration) error
}

type Service struct {
	pool  *pgxpool.Pool
	q     *sqlcgen.Queries
	cache Cache
}

func NewService(pool *pgxpool.Pool, cache ...Cache) *Service {
	var c Cache
	if len(cache) > 0 {
		c = cache[0]
	}
	return &Service{
		pool:  pool,
		q:     sqlcgen.New(pool),
		cache: c,
	}
}

type DatasetInfo struct {
	VersionID   string                  `json:"version_id"`
	Status      string                  `json:"status"`
	PublishedAt *time.Time              `json:"published_at,omitempty"`
	Manifest    json.RawMessage         `json:"manifest"`
	Sources     []sqlcgen.ProvenanceSource `json:"sources"`
}

func (s *Service) GetActiveDataset(ctx context.Context) (*DatasetInfo, error) {
	dv, err := s.q.GetActiveDatasetVersion(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoActiveDataset
		}
		return nil, fmt.Errorf("get active dataset version: %w", err)
	}
	sources, err := s.q.ListProvenanceSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("list provenance sources: %w", err)
	}
	return &DatasetInfo{
		VersionID:   dv.VersionID,
		Status:      dv.Status,
		PublishedAt: dv.PublishedAt,
		Manifest:    json.RawMessage(dv.Manifest),
		Sources:     sources,
	}, nil
}

func (s *Service) activeVersionID(ctx context.Context) (string, error) {
	dv, err := s.q.GetActiveDatasetVersion(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNoActiveDataset
		}
		return "", fmt.Errorf("lookup active dataset version: %w", err)
	}
	return dv.VersionID, nil
}

type SearchParams struct {
	Query       string
	Route       string
	CountryCode string
	ATCPrefix   string
	Limit       int32
	Offset      int32
}

type SearchResult struct {
	DatasetVersion string                        `json:"dataset_version"`
	Limit          int32                         `json:"limit"`
	Offset         int32                         `json:"offset"`
	Count          int                           `json:"count"`
	Items          []sqlcgen.SearchClinicalDrugsRow `json:"items"`
}

func (s *Service) SearchDrugs(ctx context.Context, p SearchParams) (*SearchResult, error) {
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	if p.Offset < 0 {
		p.Offset = 0
	}

	rows, err := s.q.SearchClinicalDrugs(ctx, sqlcgen.SearchClinicalDrugsParams{
		Query:            strings.TrimSpace(p.Query),
		DatasetVersionID: ver,
		Route:            toPgText(p.Route),
		CountryCode:      toPgText(p.CountryCode),
		AtcPrefix:        toPgText(p.ATCPrefix),
		PageOffset:       p.Offset,
		PageLimit:        p.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("search clinical drugs: %w", err)
	}

	return &SearchResult{
		DatasetVersion: ver,
		Limit:          p.Limit,
		Offset:         p.Offset,
		Count:          len(rows),
		Items:          rows,
	}, nil
}

type DrugIngredientDetail struct {
	SubstanceID         uuid.UUID       `json:"substance_id"`
	UNII                string          `json:"unii,omitempty"`
	INNName             string          `json:"inn_name"`
	DisplayName         string          `json:"display_name"`
	SubstanceType       string          `json:"substance_type"`
	BasisOfStrengthName string          `json:"basis_of_strength_name,omitempty"`
	NumeratorValue      decimal.Decimal `json:"numerator_value"`
	NumeratorUCUM       string          `json:"numerator_ucum"`
	DenominatorValue    decimal.Decimal `json:"denominator_value"`
	DenominatorUCUM     string          `json:"denominator_ucum"`
}

type ProductDetail struct {
	ProductID         uuid.UUID                `json:"product_id"`
	CountryCode       string                   `json:"country_code"`
	BrandName         string                   `json:"brand_name"`
	IsGeneric         bool                     `json:"is_generic"`
	ManufacturerName  string                   `json:"manufacturer_name,omitempty"`
	RegulatoryAgency  string                   `json:"regulatory_agency"`
	MarketingStatus   string                   `json:"marketing_status"`
	ApprovalNumber    string                   `json:"approval_number,omitempty"`
	MonographSections json.RawMessage          `json:"monograph_sections,omitempty"`
	Packages          []sqlcgen.ProductPackage `json:"packages"`
}

type DrugDetail struct {
	DatasetVersion string                 `json:"dataset_version"`
	ClinicalDrugID uuid.UUID              `json:"clinical_drug_id"`
	RxCUI          string                 `json:"rxcui,omitempty"`
	CanonicalName  string                 `json:"canonical_name"`
	DosageForm     string                 `json:"dosage_form"`
	Route          string                 `json:"route"`
	IsCombination  bool                   `json:"is_combination"`
	Provenance     json.RawMessage        `json:"provenance"`
	Ingredients    []DrugIngredientDetail `json:"ingredients,omitempty"`
	Products       []ProductDetail        `json:"products,omitempty"`
}

func (s *Service) GetDrugByID(ctx context.Context, id uuid.UUID, includeIngredients, includeProducts bool, countryCode string) (*DrugDetail, error) {
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	normCountry := strings.ToUpper(strings.TrimSpace(countryCode))
	cacheKey := fmt.Sprintf("rxguard:v:%s:drug:%s:ing:%t:prod:%t:cc:%s", ver, id.String(), includeIngredients, includeProducts, normCountry)
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, cacheKey); err == nil && ok {
			var cached DrugDetail
			if err := json.Unmarshal(raw, &cached); err == nil {
				return &cached, nil
			}
		}
	}

	row, err := s.q.GetClinicalDrugByID(ctx, sqlcgen.GetClinicalDrugByIDParams{
		ClinicalDrugID:   id,
		DatasetVersionID: ver,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get clinical drug: %w", err)
	}

	out := &DrugDetail{
		DatasetVersion: ver,
		ClinicalDrugID: row.ClinicalDrugID,
		RxCUI:          row.Rxcui.String,
		CanonicalName:  row.CanonicalName,
		DosageForm:     row.DosageForm,
		Route:          row.Route,
		IsCombination:  row.IsCombination,
		Provenance:     json.RawMessage(row.Provenance),
	}

	if includeIngredients {
		ings, err := s.q.GetClinicalDrugIngredients(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("get clinical drug ingredients: %w", err)
		}
		out.Ingredients = make([]DrugIngredientDetail, 0, len(ings))
		for _, ing := range ings {
			out.Ingredients = append(out.Ingredients, DrugIngredientDetail{
				SubstanceID:         ing.SubstanceID,
				UNII:                ing.SubstanceUnii.String,
				INNName:             ing.SubstanceInnName,
				DisplayName:         ing.SubstanceDisplayName,
				SubstanceType:       ing.SubstanceType,
				BasisOfStrengthName: ing.BasisOfStrengthName.String,
				NumeratorValue:      ing.NumeratorValue,
				NumeratorUCUM:       ing.NumeratorUcum,
				DenominatorValue:    ing.DenominatorValue,
				DenominatorUCUM:     ing.DenominatorUcum,
			})
		}
	}

	if includeProducts {
		prods, err := s.q.GetProductsByClinicalDrug(ctx, sqlcgen.GetProductsByClinicalDrugParams{
			ClinicalDrugID:   id,
			DatasetVersionID: ver,
			CountryCode:      toPgText(normCountry),
		})
		if err != nil {
			return nil, fmt.Errorf("get products: %w", err)
		}
		out.Products = make([]ProductDetail, 0, len(prods))
		for _, p := range prods {
			pkgs, err := s.q.GetPackagesByProductID(ctx, p.ProductID)
			if err != nil {
				return nil, fmt.Errorf("get packages: %w", err)
			}
			out.Products = append(out.Products, ProductDetail{
				ProductID:         p.ProductID,
				CountryCode:       strings.TrimSpace(p.CountryCode),
				BrandName:         p.BrandName,
				IsGeneric:         p.IsGeneric,
				ManufacturerName:  p.ManufacturerName.String,
				RegulatoryAgency:  p.RegulatoryAgency,
				MarketingStatus:   p.MarketingStatus,
				ApprovalNumber:    p.ApprovalNumber.String,
				MonographSections: json.RawMessage(p.MonographSections),
				Packages:          pkgs,
			})
		}
	}

	if s.cache != nil {
		if b, err := json.Marshal(out); err == nil {
			_ = s.cache.Set(ctx, cacheKey, b, 15*time.Minute)
		}
	}

	return out, nil
}

type SubstanceDetail struct {
	DatasetVersion   string                                `json:"dataset_version"`
	SubstanceID      uuid.UUID                             `json:"substance_id"`
	UNII             string                                `json:"unii,omitempty"`
	CASNumber        string                                `json:"cas_number,omitempty"`
	INNName          string                                `json:"inn_name"`
	DisplayName      string                                `json:"display_name"`
	SubstanceType    string                                `json:"substance_type"`
	ParentMoietyID   *uuid.UUID                            `json:"parent_moiety_id,omitempty"`
	MolecularFormula string                                `json:"molecular_formula,omitempty"`
	MolecularWeight  *decimal.Decimal                      `json:"molecular_weight,omitempty"`
	PKProfile        json.RawMessage                       `json:"pk_profile"`
	ClinicalFlags    json.RawMessage                       `json:"clinical_flags"`
	Classes          []sqlcgen.GetClassesBySubstanceIDRow  `json:"classes"`
	ChildSalts       []sqlcgen.GetChildSaltsByMoietyIDRow  `json:"child_salts"`
}

func (s *Service) GetSubstanceByID(ctx context.Context, id uuid.UUID) (*SubstanceDetail, error) {
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	cacheKey := fmt.Sprintf("rxguard:v:%s:substance:%s", ver, id.String())
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, cacheKey); err == nil && ok {
			var cached SubstanceDetail
			if err := json.Unmarshal(raw, &cached); err == nil {
				return &cached, nil
			}
		}
	}

	row, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{
		SubstanceID:      id,
		DatasetVersionID: ver,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get substance: %w", err)
	}
	classes, err := s.q.GetClassesBySubstanceID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get substance classes: %w", err)
	}
	salts, err := s.q.GetChildSaltsByMoietyID(ctx, sqlcgen.GetChildSaltsByMoietyIDParams{
		ParentMoietyID:   uuid.NullUUID{UUID: id, Valid: true},
		DatasetVersionID: ver,
	})
	if err != nil {
		return nil, fmt.Errorf("get child salts: %w", err)
	}

	out := &SubstanceDetail{
		DatasetVersion:   ver,
		SubstanceID:      row.SubstanceID,
		UNII:             row.Unii.String,
		CASNumber:        row.CasNumber.String,
		INNName:          row.InnName,
		DisplayName:      row.DisplayName,
		SubstanceType:    row.SubstanceType,
		MolecularFormula: row.MolecularFormula.String,
		PKProfile:        json.RawMessage(row.PkProfile),
		ClinicalFlags:    json.RawMessage(row.ClinicalFlags),
		Classes:          classes,
		ChildSalts:       salts,
	}
	if row.ParentMoietyID.Valid {
		pid := row.ParentMoietyID.UUID
		out.ParentMoietyID = &pid
	}
	if row.MolecularWeight.Valid {
		mw := row.MolecularWeight.Decimal
		out.MolecularWeight = &mw
	}
	if s.cache != nil {
		if b, err := json.Marshal(out); err == nil {
			_ = s.cache.Set(ctx, cacheKey, b, 15*time.Minute)
		}
	}

	return out, nil
}

type CodeInput struct {
	System string `json:"system"`
	Code   string `json:"code"`
}

type ResolvedCode struct {
	System         string                             `json:"system"`
	InputCode      string                             `json:"input_code"`
	NormalizedCode string                             `json:"normalized_code"`
	Matches        []sqlcgen.ResolveExternalCodeRow   `json:"matches"`
}

type ResolveResult struct {
	DatasetVersion string              `json:"dataset_version"`
	Resolved       []ResolvedCode      `json:"resolved"`
	Unmapped       []ddi.UnmappedInput `json:"unmapped"`
}

func (s *Service) ResolveCodes(ctx context.Context, inputs []CodeInput) (*ResolveResult, error) {
	if len(inputs) == 0 || len(inputs) > 100 {
		return nil, fmt.Errorf("%w: codes must contain between 1 and 100 items", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	resolved := []ResolvedCode{}
	unmapped := []ddi.UnmappedInput{}

	for i, in := range inputs {
		sys := strings.ToUpper(strings.TrimSpace(in.System))
		code := strings.TrimSpace(in.Code)
		norm := code
		if sys == "NDC" {
			n, err := terminology.NormalizeNDC(code)
			if err != nil {
				unmapped = append(unmapped, ddi.UnmappedInput{
					Field:  fmt.Sprintf("codes[%d]", i),
					System: sys,
					Code:   code,
					Reason: "invalid_ndc_format",
				})
				continue
			}
			norm = n
		}

		matches, err := s.q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
			DatasetVersionID: ver,
			CodeSystem:       sys,
			CodeValue:        norm,
		})
		if err != nil {
			return nil, fmt.Errorf("resolve code %s:%s: %w", sys, norm, err)
		}
		if len(matches) == 0 {
			unmapped = append(unmapped, ddi.UnmappedInput{
				Field:  fmt.Sprintf("codes[%d]", i),
				System: sys,
				Code:   code,
				Reason: "code_not_found",
			})
			continue
		}
		resolved = append(resolved, ResolvedCode{
			System:         sys,
			InputCode:      code,
			NormalizedCode: norm,
			Matches:        matches,
		})
	}

	return &ResolveResult{
		DatasetVersion: ver,
		Resolved:       resolved,
		Unmapped:       unmapped,
	}, nil
}

type InteractionCheckResponse struct {
	DatasetVersion       string               `json:"dataset_version"`
	EvaluatedAt          time.Time            `json:"evaluated_at"`
	IncompleteEvaluation bool                 `json:"incomplete_evaluation"`
	UnmappedInputs       []ddi.UnmappedInput  `json:"unmapped_inputs"`
	HighestSeverity      ddi.Severity         `json:"highest_severity"`
	TotalFound           int                  `json:"total_found"`
	Alerts               []ddi.Alert          `json:"alerts"`
	Disclaimer           string               `json:"disclaimer"`
}

// CheckInteractions resolves clinical codes into active moieties & ATC classes and runs the pure DDI engine.
func (s *Service) CheckInteractions(ctx context.Context, inputs []CodeInput) (*InteractionCheckResponse, error) {
	if len(inputs) < 2 || len(inputs) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 2 and 50 items", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds := make([]ddi.MedicationContext, 0, len(inputs))
	unmapped := []ddi.UnmappedInput{}

	for i, in := range inputs {
		sys := strings.ToUpper(strings.TrimSpace(in.System))
		code := strings.TrimSpace(in.Code)
		norm := code
		if sys == "NDC" {
			n, err := terminology.NormalizeNDC(code)
			if err != nil {
				unmapped = append(unmapped, ddi.UnmappedInput{
					Field:  fmt.Sprintf("medications[%d]", i),
					System: sys,
					Code:   code,
					Reason: "invalid_ndc_format",
				})
				continue
			}
			norm = n
		}

		matches, err := s.q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
			DatasetVersionID: ver,
			CodeSystem:       sys,
			CodeValue:        norm,
		})
		if err != nil {
			return nil, fmt.Errorf("resolve medication %s:%s: %w", sys, norm, err)
		}
		if len(matches) == 0 {
			unmapped = append(unmapped, ddi.UnmappedInput{
				Field:  fmt.Sprintf("medications[%d]", i),
				System: sys,
				Code:   code,
				Reason: "code_not_found",
			})
			continue
		}

		medCtx, err := s.expandMatchToMedicationContext(ctx, ver, sys+":"+code, matches)
		if err != nil {
			return nil, err
		}
		meds = append(meds, medCtx)
	}

	rawRules, err := s.q.ListInteractionRulesByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list interaction rules: %w", err)
	}
	rules := make([]ddi.Rule, 0, len(rawRules))
	for _, rr := range rawRules {
		ms, cits, err := ddi.ParseRuleSpec(rr.MatchSpec, rr.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse rule %s: %w", rr.RuleID, err)
		}
		rules = append(rules, ddi.Rule{
			RuleID:            rr.RuleID,
			RuleKind:          rr.RuleKind,
			Severity:          ddi.Severity(rr.Severity),
			EvidenceLevel:     rr.EvidenceLevel,
			MechanismCategory: rr.MechanismCategory,
			Directionality:    rr.Directionality,
			MatchSpec:         ms,
			ClinicalEffects:   rr.ClinicalEffects,
			Management:        rr.Management,
			Citations:         cits,
		})
	}

	eval := ddi.Evaluate(meds, rules, unmapped)
	return &InteractionCheckResponse{
		DatasetVersion:       ver,
		EvaluatedAt:          time.Now().UTC(),
		IncompleteEvaluation: eval.IncompleteEvaluation,
		UnmappedInputs:       eval.UnmappedInputs,
		HighestSeverity:      eval.HighestSeverity,
		TotalFound:           eval.TotalFound,
		Alerts:               eval.Alerts,
		Disclaimer:           ClinicalDisclaimer,
	}, nil
}

func (s *Service) expandMatchToMedicationContext(ctx context.Context, ver, inputCode string, matches []sqlcgen.ResolveExternalCodeRow) (ddi.MedicationContext, error) {
	// Prefer clinical_drug match (carries route + full M:N ingredients), fallback to substance
	for _, m := range matches {
		if m.EntityType == "clinical_drug" {
			cd, err := s.q.GetClinicalDrugByID(ctx, sqlcgen.GetClinicalDrugByIDParams{
				ClinicalDrugID:   m.EntityID,
				DatasetVersionID: ver,
			})
			if err != nil {
				return ddi.MedicationContext{}, err
			}
			ings, err := s.q.GetClinicalDrugIngredients(ctx, m.EntityID)
			if err != nil {
				return ddi.MedicationContext{}, err
			}
			uniis := []string{}
			atcs := []string{}
			for _, ing := range ings {
				if ing.SubstanceUnii.Valid {
					uniis = append(uniis, ing.SubstanceUnii.String)
				}
				// Also include parent moiety UNII when ingredient is a salt (e.g. amlodipine besylate -> amlodipine)
				if ing.ParentMoietyID.Valid {
					if parent, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{
						SubstanceID:      ing.ParentMoietyID.UUID,
						DatasetVersionID: ver,
					}); err == nil && parent.Unii.Valid {
						uniis = append(uniis, parent.Unii.String)
					}
				}
				classes, err := s.q.GetClassesBySubstanceID(ctx, ing.SubstanceID)
				if err == nil {
					for _, c := range classes {
						if c.System == "WHO_ATC" {
							atcs = append(atcs, c.Code)
						}
					}
				}
			}
			return ddi.MedicationContext{
				InputCode:      inputCode,
				DisplayName:    cd.CanonicalName,
				Route:          cd.Route,
				SubstanceUNIIs: uniis,
				ATCCodes:       atcs,
			}, nil
		}
	}

	// Substance-level match (e.g. UNII or ATC input)
	m := matches[0]
	sub, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{
		SubstanceID:      m.EntityID,
		DatasetVersionID: ver,
	})
	if err != nil {
		return ddi.MedicationContext{}, err
	}
	uniis := []string{}
	if sub.Unii.Valid {
		uniis = append(uniis, sub.Unii.String)
	}
	atcs := []string{}
	classes, _ := s.q.GetClassesBySubstanceID(ctx, sub.SubstanceID)
	for _, c := range classes {
		if c.System == "WHO_ATC" {
			atcs = append(atcs, c.Code)
		}
	}
	return ddi.MedicationContext{
		InputCode:      inputCode,
		DisplayName:    sub.DisplayName,
		Route:          "ORAL", // Default systemic assumption when substance-only code supplied
		SubstanceUNIIs: uniis,
		ATCCodes:       atcs,
	}, nil
}

func toPgText(s string) pgtype.Text {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: trimmed, Valid: true}
}
