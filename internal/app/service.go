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
	ErrNotFound        = errors.New("resource not found")
	ErrNoActiveDataset = errors.New("no active dataset version published")
	ErrInvalidInput    = errors.New("invalid input")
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
	rules *ruleCache
}

func NewService(pool *pgxpool.Pool, cache Cache) *Service {
	return &Service{
		pool:  pool,
		q:     sqlcgen.New(pool),
		cache: cache,
		rules: newRuleCache(),
	}
}

type DatasetInfo struct {
	VersionID   string                     `json:"version_id"`
	Status      string                     `json:"status"`
	PublishedAt *time.Time                 `json:"published_at,omitempty"`
	Manifest    json.RawMessage            `json:"manifest"`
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

// DatasetMetricsSnapshot summarizes active snapshot age and entity counts for Prometheus observability.
type DatasetMetricsSnapshot struct {
	VersionID                  string
	PublishedAt                *time.Time
	AgeSeconds                 float64
	DrugsTotal                 int64
	ProductsTotal              int64
	ScreenedSubstancesTotal    int64
	CatalogOnlySubstancesTotal int64
}

// GetDatasetMetrics fetches live catalog size and freshness statistics for the active dataset version.
func (s *Service) GetDatasetMetrics(ctx context.Context) (*DatasetMetricsSnapshot, error) {
	row, err := s.q.GetActiveDatasetMetrics(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoActiveDataset
		}
		return nil, fmt.Errorf("get active dataset metrics: %w", err)
	}
	var age float64
	if row.PublishedAt != nil {
		age = time.Since(*row.PublishedAt).Seconds()
	}
	return &DatasetMetricsSnapshot{
		VersionID:                  row.VersionID,
		PublishedAt:                row.PublishedAt,
		AgeSeconds:                 age,
		DrugsTotal:                 row.DrugsTotal,
		ProductsTotal:              row.ProductsTotal,
		ScreenedSubstancesTotal:    row.ScreenedSubstancesTotal,
		CatalogOnlySubstancesTotal: row.CatalogOnlySubstancesTotal,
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
	DatasetVersion string                           `json:"dataset_version"`
	Limit          int32                            `json:"limit"`
	Offset         int32                            `json:"offset"`
	Count          int                              `json:"count"`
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
	CDSCoverage         string          `json:"cds_coverage"`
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
	TotalProducts  *int64                 `json:"total_products,omitempty"`
}

type DrugLookupOptions struct {
	IncludeIngredients bool
	IncludeProducts    bool
	IncludeMonograph   bool
	CountryCode        string
	ProductsLimit      int32
}

type DrugProductsPage struct {
	DatasetVersion string          `json:"dataset_version"`
	ClinicalDrugID uuid.UUID       `json:"clinical_drug_id"`
	Total          int64           `json:"total"`
	Limit          int32           `json:"limit"`
	Offset         int32           `json:"offset"`
	Count          int             `json:"count"`
	Items          []ProductDetail `json:"items"`
}

func normalizeProductsLimit(limit int32) int32 {
	if limit <= 0 {
		return 25
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func (s *Service) GetDrugByID(ctx context.Context, id uuid.UUID, opts DrugLookupOptions) (*DrugDetail, error) {
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	normCountry := strings.ToUpper(strings.TrimSpace(opts.CountryCode))
	prodLimit := normalizeProductsLimit(opts.ProductsLimit)
	cacheKey := fmt.Sprintf("rxguard:v:%s:drug:%s:ing:%t:prod:%t:mono:%t:pl:%d:cc:%s",
		ver, id.String(), opts.IncludeIngredients, opts.IncludeProducts, opts.IncludeMonograph, prodLimit, normCountry)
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

	out, err := s.hydrateDrugDetail(ctx, ver, row, opts, normCountry, prodLimit)
	if err != nil {
		return nil, err
	}

	if s.cache != nil {
		if b, err := json.Marshal(out); err == nil {
			_ = s.cache.Set(ctx, cacheKey, b, 15*time.Minute)
		}
	}

	return out, nil
}

// GetDrugByRxCUI resolves a clinical drug by its stable RxNorm SCD RxCUI across snapshot upgrades.
func (s *Service) GetDrugByRxCUI(ctx context.Context, rxcui string, opts DrugLookupOptions) (*DrugDetail, error) {
	code := strings.TrimSpace(rxcui)
	if code == "" {
		return nil, fmt.Errorf("%w: rxcui is required", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	normCountry := strings.ToUpper(strings.TrimSpace(opts.CountryCode))
	prodLimit := normalizeProductsLimit(opts.ProductsLimit)
	cacheKey := fmt.Sprintf("rxguard:v:%s:rxcui:%s:ing:%t:prod:%t:mono:%t:pl:%d:cc:%s",
		ver, code, opts.IncludeIngredients, opts.IncludeProducts, opts.IncludeMonograph, prodLimit, normCountry)
	if s.cache != nil {
		if raw, ok, err := s.cache.Get(ctx, cacheKey); err == nil && ok {
			var cached DrugDetail
			if err := json.Unmarshal(raw, &cached); err == nil {
				return &cached, nil
			}
		}
	}

	row, err := s.q.GetClinicalDrugByRxCUI(ctx, sqlcgen.GetClinicalDrugByRxCUIParams{
		Rxcui:            toPgText(code),
		DatasetVersionID: ver,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get clinical drug by rxcui: %w", err)
	}

	out, err := s.hydrateDrugDetail(ctx, ver, sqlcgen.GetClinicalDrugByIDRow(row), opts, normCountry, prodLimit)
	if err != nil {
		return nil, err
	}

	if s.cache != nil {
		if b, err := json.Marshal(out); err == nil {
			_ = s.cache.Set(ctx, cacheKey, b, 15*time.Minute)
		}
	}

	return out, nil
}

// ListDrugProducts returns a paginated list of marketed products and batched packages for a clinical drug.
func (s *Service) ListDrugProducts(ctx context.Context, id uuid.UUID, countryCode string, includeMonograph bool, limit, offset int32) (*DrugProductsPage, error) {
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.q.GetClinicalDrugByID(ctx, sqlcgen.GetClinicalDrugByIDParams{
		ClinicalDrugID:   id,
		DatasetVersionID: ver,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("verify clinical drug: %w", err)
	}

	normCountry := strings.ToUpper(strings.TrimSpace(countryCode))
	limit = normalizeProductsLimit(limit)
	if offset < 0 {
		offset = 0
	}

	total, err := s.q.CountProductsByClinicalDrug(ctx, sqlcgen.CountProductsByClinicalDrugParams{
		ClinicalDrugID:   id,
		DatasetVersionID: ver,
		CountryCode:      toPgText(normCountry),
	})
	if err != nil {
		return nil, fmt.Errorf("count products: %w", err)
	}

	prods, err := s.q.GetProductsByClinicalDrugPaginated(ctx, sqlcgen.GetProductsByClinicalDrugPaginatedParams{
		ClinicalDrugID:   id,
		DatasetVersionID: ver,
		CountryCode:      toPgText(normCountry),
		PageLimit:        limit,
		PageOffset:       offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list products paginated: %w", err)
	}

	items, err := s.hydrateProducts(ctx, prods, includeMonograph)
	if err != nil {
		return nil, err
	}

	return &DrugProductsPage{
		DatasetVersion: ver,
		ClinicalDrugID: id,
		Total:          total,
		Limit:          limit,
		Offset:         offset,
		Count:          len(items),
		Items:          items,
	}, nil
}

func (s *Service) hydrateDrugDetail(ctx context.Context, ver string, row sqlcgen.GetClinicalDrugByIDRow, opts DrugLookupOptions, normCountry string, prodLimit int32) (*DrugDetail, error) {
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

	if opts.IncludeIngredients {
		ings, err := s.q.GetClinicalDrugIngredients(ctx, row.ClinicalDrugID)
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
				CDSCoverage:         ing.EffectiveCdsCoverage,
				BasisOfStrengthName: ing.BasisOfStrengthName.String,
				NumeratorValue:      ing.NumeratorValue,
				NumeratorUCUM:       ing.NumeratorUcum,
				DenominatorValue:    ing.DenominatorValue,
				DenominatorUCUM:     ing.DenominatorUcum,
			})
		}
	}

	if opts.IncludeProducts {
		total, err := s.q.CountProductsByClinicalDrug(ctx, sqlcgen.CountProductsByClinicalDrugParams{
			ClinicalDrugID:   row.ClinicalDrugID,
			DatasetVersionID: ver,
			CountryCode:      toPgText(normCountry),
		})
		if err != nil {
			return nil, fmt.Errorf("count products: %w", err)
		}
		prods, err := s.q.GetProductsByClinicalDrugPaginated(ctx, sqlcgen.GetProductsByClinicalDrugPaginatedParams{
			ClinicalDrugID:   row.ClinicalDrugID,
			DatasetVersionID: ver,
			CountryCode:      toPgText(normCountry),
			PageLimit:        prodLimit,
			PageOffset:       0,
		})
		if err != nil {
			return nil, fmt.Errorf("get products: %w", err)
		}
		items, err := s.hydrateProducts(ctx, prods, opts.IncludeMonograph)
		if err != nil {
			return nil, err
		}
		out.Products = items
		out.TotalProducts = &total
	}

	return out, nil
}

func (s *Service) hydrateProducts(ctx context.Context, prods []sqlcgen.GetProductsByClinicalDrugPaginatedRow, includeMonograph bool) ([]ProductDetail, error) {
	if len(prods) == 0 {
		return []ProductDetail{}, nil
	}

	prodIDs := make([]uuid.UUID, 0, len(prods))
	for _, p := range prods {
		prodIDs = append(prodIDs, p.ProductID)
	}
	allPkgs, err := s.q.GetPackagesByProductIDs(ctx, prodIDs)
	if err != nil {
		return nil, fmt.Errorf("batch get packages: %w", err)
	}
	pkgsByProd := make(map[uuid.UUID][]sqlcgen.ProductPackage, len(prods))
	for _, pkg := range allPkgs {
		pkgsByProd[pkg.ProductID] = append(pkgsByProd[pkg.ProductID], pkg)
	}

	out := make([]ProductDetail, 0, len(prods))
	for _, p := range prods {
		pkgs := pkgsByProd[p.ProductID]
		if pkgs == nil {
			pkgs = []sqlcgen.ProductPackage{}
		}
		detail := ProductDetail{
			ProductID:        p.ProductID,
			CountryCode:      strings.TrimSpace(p.CountryCode),
			BrandName:        p.BrandName,
			IsGeneric:        p.IsGeneric,
			ManufacturerName: p.ManufacturerName.String,
			RegulatoryAgency: p.RegulatoryAgency,
			MarketingStatus:  p.MarketingStatus,
			ApprovalNumber:   p.ApprovalNumber.String,
			Packages:         pkgs,
		}
		if includeMonograph && len(p.MonographSections) > 0 && string(p.MonographSections) != "{}" {
			detail.MonographSections = json.RawMessage(p.MonographSections)
		}
		out = append(out, detail)
	}
	return out, nil
}

type SubstanceDetail struct {
	DatasetVersion   string                               `json:"dataset_version"`
	SubstanceID      uuid.UUID                            `json:"substance_id"`
	UNII             string                               `json:"unii,omitempty"`
	CASNumber        string                               `json:"cas_number,omitempty"`
	INNName          string                               `json:"inn_name"`
	DisplayName      string                               `json:"display_name"`
	SubstanceType    string                               `json:"substance_type"`
	CDSCoverage      string                               `json:"cds_coverage"`
	ParentMoietyID   *uuid.UUID                           `json:"parent_moiety_id,omitempty"`
	MolecularFormula string                               `json:"molecular_formula,omitempty"`
	MolecularWeight  *decimal.Decimal                     `json:"molecular_weight,omitempty"`
	PKProfile        json.RawMessage                      `json:"pk_profile"`
	ClinicalFlags    json.RawMessage                      `json:"clinical_flags"`
	Classes          []sqlcgen.GetClassesBySubstanceIDRow `json:"classes"`
	ChildSalts       []sqlcgen.GetChildSaltsByMoietyIDRow `json:"child_salts"`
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
		CDSCoverage:      row.CdsCoverage,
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
	System         string                           `json:"system"`
	InputCode      string                           `json:"input_code"`
	NormalizedCode string                           `json:"normalized_code"`
	Matches        []sqlcgen.ResolveExternalCodeRow `json:"matches"`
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
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput    `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       ddi.Severity           `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []ddi.Alert            `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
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

	medInputs := make([]MedicationInput, 0, len(inputs))
	for _, in := range inputs {
		medInputs = append(medInputs, MedicationInput{System: in.System, Code: in.Code})
	}
	resolved, unmapped, err := s.resolveMedicationInputs(ctx, ver, medInputs)
	if err != nil {
		return nil, err
	}
	atcBySub, _, err := s.batchLoadClasses(ctx, resolved, nil)
	if err != nil {
		return nil, err
	}
	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	meds := buildDDIMedContexts(resolved, atcBySub)
	eval := ddi.Evaluate(meds, ruleset.ddiRules, unmapped)
	unscreened, covSummary := summarizeCoverage(resolved, unmapped)

	return &InteractionCheckResponse{
		DatasetVersion:        ver,
		EvaluatedAt:           time.Now().UTC(),
		IncompleteEvaluation:  eval.IncompleteEvaluation || len(unscreened) > 0,
		UnmappedInputs:        eval.UnmappedInputs,
		UnscreenedMedications: unscreened,
		CoverageSummary:       covSummary,
		HighestSeverity:       eval.HighestSeverity,
		TotalFound:            eval.TotalFound,
		Alerts:                eval.Alerts,
		Disclaimer:            ClinicalDisclaimer,
	}, nil
}

func toPgText(s string) pgtype.Text {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: trimmed, Valid: true}
}
