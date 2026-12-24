package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/duplication"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
	"github.com/Khatchi/rxguard/internal/domain/cds/regimen"
	"github.com/Khatchi/rxguard/internal/domain/terminology"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/google/uuid"
)

type MedicationInput struct {
	System string                 `json:"system"`
	Code   string                 `json:"code"`
	Dose   *dosing.PrescribedDose `json:"dose,omitempty"`
}

type AllergyInput struct {
	System       string               `json:"system"`
	Code         string               `json:"code"`
	ReactionType allergy.ReactionType `json:"reaction_type,omitempty"`
}

type DosingEvaluateRequest struct {
	Medications []MedicationInput     `json:"medications"`
	Patient     *metrics.PatientInput `json:"patient,omitempty"`
}

type CoverageLevel string

const (
	CoverageFull        CoverageLevel = "full"
	CoveragePartial     CoverageLevel = "partial"
	CoverageCatalogOnly CoverageLevel = "catalog_only"
)

type UnscreenedMedication struct {
	InputCode   string        `json:"input_code"`
	DisplayName string        `json:"display_name"`
	Coverage    CoverageLevel `json:"coverage"`
	Reason      string        `json:"reason"`
}

type CoverageSummary struct {
	ScreenedCount    int `json:"screened_count"`
	PartialCount     int `json:"partial_count"`
	CatalogOnlyCount int `json:"catalog_only_count"`
	UnmappedCount    int `json:"unmapped_count"`
}

type DosingEvaluateResponse struct {
	DatasetVersion        string                  `json:"dataset_version"`
	EvaluatedAt           time.Time               `json:"evaluated_at"`
	IncompleteEvaluation  bool                    `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput     `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication  `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary         `json:"coverage_summary"`
	PatientMetrics        *metrics.PatientMetrics `json:"patient_metrics,omitempty"`
	HighestSeverity       ddi.Severity            `json:"highest_severity"`
	TotalFound            int                     `json:"total_found"`
	Alerts                []dosing.Alert          `json:"alerts"`
	Disclaimer            string                  `json:"disclaimer"`
}

type AllergyCheckRequest struct {
	Medications  []MedicationInput `json:"medications"`
	Allergies    []AllergyInput    `json:"allergies"`
	MinRiskLevel string            `json:"min_risk_level,omitempty"` // negligible (default) | low | moderate | high
}

type AllergyCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput    `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       ddi.Severity           `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []allergy.Alert        `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

type PGxCheckRequest struct {
	Medications []MedicationInput   `json:"medications"`
	Genotypes   []pgx.GenotypeInput `json:"genotypes"`
}

type PGxCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput    `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       ddi.Severity           `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []pgx.Alert            `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

// DuplicationCheckRequest specifies medications to screen for exact-moiety and class duplication.
type DuplicationCheckRequest struct {
	Medications []MedicationInput `json:"medications"`
}

// DuplicationCheckResponse reports exact active-ingredient and therapeutic-class duplication findings.
type DuplicationCheckResponse struct {
	DatasetVersion        string                 `json:"dataset_version"`
	EvaluatedAt           time.Time              `json:"evaluated_at"`
	IncompleteEvaluation  bool                   `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput    `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary        `json:"coverage_summary"`
	HighestSeverity       ddi.Severity           `json:"highest_severity"`
	TotalFound            int                    `json:"total_found"`
	Alerts                []duplication.Alert    `json:"alerts"`
	Disclaimer            string                 `json:"disclaimer"`
}

type RegimenReviewRequest struct {
	Medications  []MedicationInput     `json:"medications"`
	Allergies    []AllergyInput        `json:"allergies,omitempty"`
	Genotypes    []pgx.GenotypeInput   `json:"genotypes,omitempty"`
	Patient      *metrics.PatientInput `json:"patient,omitempty"`
	MinRiskLevel string                `json:"min_risk_level,omitempty"` // negligible (default) | low | moderate | high
}

type RegimenReviewResponse struct {
	DatasetVersion        string                  `json:"dataset_version"`
	EvaluatedAt           time.Time               `json:"evaluated_at"`
	IncompleteEvaluation  bool                    `json:"incomplete_evaluation"`
	UnmappedInputs        []ddi.UnmappedInput     `json:"unmapped_inputs"`
	UnscreenedMedications []UnscreenedMedication  `json:"unscreened_medications"`
	CoverageSummary       CoverageSummary         `json:"coverage_summary"`
	PatientMetrics        *metrics.PatientMetrics `json:"patient_metrics,omitempty"`
	Summary               regimen.Summary         `json:"summary"`
	Interactions          []ddi.Alert             `json:"interactions"`
	DosingAlerts          []dosing.Alert          `json:"dosing_alerts"`
	AllergyAlerts         []allergy.Alert         `json:"allergy_alerts"`
	PGxAlerts             []pgx.Alert             `json:"pgx_alerts"`
	DuplicationAlerts     []duplication.Alert     `json:"duplication_alerts"`
	Disclaimer            string                  `json:"disclaimer"`
}

type resolvedMed struct {
	InputCode    string
	DisplayName  string
	Route        string
	SubstanceIDs []uuid.UUID
	UNIIs        []string
	Ingredients  []duplication.IngredientRef
	Coverage     CoverageLevel
	Dose         *dosing.PrescribedDose
}

type resolvedAllergy struct {
	InputCode    string
	AllergenName string
	SubstanceID  uuid.UUID
	UNII         string
	ReactionType allergy.ReactionType
}

func (s *Service) EvaluateDosing(ctx context.Context, req DosingEvaluateRequest) (*DosingEvaluateResponse, error) {
	if len(req.Medications) == 0 || len(req.Medications) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 1 and 50 items", ErrInvalidInput)
	}
	var pm *metrics.PatientMetrics
	if req.Patient != nil {
		calc, err := metrics.Calculate(*req.Patient)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		pm = calc
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds, unmapped, err := s.resolveMedicationInputs(ctx, ver, req.Medications)
	if err != nil {
		return nil, err
	}
	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	orders := make([]dosing.MedicationOrder, 0, len(meds))
	for _, m := range meds {
		orders = append(orders, dosing.MedicationOrder{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			Route:          m.Route,
			SubstanceUNIIs: m.UNIIs,
			Dose:           m.Dose,
		})
	}

	eval := dosing.Evaluate(orders, pm, ruleset.dosingRules, unmapped)
	unscreened, covSummary := summarizeCoverage(meds, unmapped)
	return &DosingEvaluateResponse{
		DatasetVersion:        ver,
		EvaluatedAt:           time.Now().UTC(),
		IncompleteEvaluation:  eval.IncompleteEvaluation || len(unscreened) > 0,
		UnmappedInputs:        eval.UnmappedInputs,
		UnscreenedMedications: unscreened,
		CoverageSummary:       covSummary,
		PatientMetrics:        pm,
		HighestSeverity:       eval.HighestSeverity,
		TotalFound:            eval.TotalFound,
		Alerts:                eval.Alerts,
		Disclaimer:            ClinicalDisclaimer,
	}, nil
}

func (s *Service) CheckAllergies(ctx context.Context, req AllergyCheckRequest) (*AllergyCheckResponse, error) {
	if len(req.Medications) == 0 || len(req.Medications) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 1 and 50 items", ErrInvalidInput)
	}
	if len(req.Allergies) == 0 || len(req.Allergies) > 50 {
		return nil, fmt.Errorf("%w: allergies must contain between 1 and 50 items", ErrInvalidInput)
	}
	minRisk, ok := allergy.ParseRiskLevel(req.MinRiskLevel)
	if !ok {
		return nil, fmt.Errorf("%w: min_risk_level must be negligible, low, moderate, or high", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds, medUnmapped, err := s.resolveMedicationInputs(ctx, ver, req.Medications)
	if err != nil {
		return nil, err
	}
	als, alUnmapped, err := s.resolveAllergyInputs(ctx, ver, req.Allergies)
	if err != nil {
		return nil, err
	}
	unmapped := slices.Concat(medUnmapped, alUnmapped)

	_, r1BySub, err := s.batchLoadClasses(ctx, meds, als)
	if err != nil {
		return nil, err
	}
	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	alMeds := buildAllergyMedContexts(meds, r1BySub)
	alCtxs := buildAllergyContexts(als, r1BySub)

	eval := allergy.Evaluate(alMeds, alCtxs, ruleset.allergyRules, unmapped, allergy.Options{MinRiskLevel: minRisk})
	unscreened, covSummary := summarizeCoverage(meds, medUnmapped)
	return &AllergyCheckResponse{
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

func (s *Service) CheckPGx(ctx context.Context, req PGxCheckRequest) (*PGxCheckResponse, error) {
	if len(req.Medications) == 0 || len(req.Medications) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 1 and 50 items", ErrInvalidInput)
	}
	if len(req.Genotypes) == 0 || len(req.Genotypes) > 25 {
		return nil, fmt.Errorf("%w: genotypes must contain between 1 and 25 items", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds, unmapped, err := s.resolveMedicationInputs(ctx, ver, req.Medications)
	if err != nil {
		return nil, err
	}
	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	pgxMeds := make([]pgx.MedicationContext, 0, len(meds))
	for _, m := range meds {
		pgxMeds = append(pgxMeds, pgx.MedicationContext{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			SubstanceUNIIs: m.UNIIs,
		})
	}

	eval := pgx.Evaluate(pgxMeds, req.Genotypes, ruleset.pgxRules, unmapped)
	unscreened, covSummary := summarizeCoverage(meds, unmapped)
	return &PGxCheckResponse{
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

// CheckDuplications evaluates exact active-moiety and therapeutic-class duplications across a regimen.
func (s *Service) CheckDuplications(ctx context.Context, req DuplicationCheckRequest) (*DuplicationCheckResponse, error) {
	if len(req.Medications) == 0 || len(req.Medications) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 1 and 50 items", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds, unmapped, err := s.resolveMedicationInputs(ctx, ver, req.Medications)
	if err != nil {
		return nil, err
	}
	atcBySub, _, err := s.batchLoadClasses(ctx, meds, nil)
	if err != nil {
		return nil, err
	}
	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	dupMeds := buildDuplicationMedContexts(meds, atcBySub)
	eval := duplication.Evaluate(dupMeds, ruleset.duplicationRules, unmapped)
	unscreened, covSummary := summarizeCoverage(meds, unmapped)
	return &DuplicationCheckResponse{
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

// ReviewRegimen runs unified clinical metrics, DDI, dosing, allergy, CPIC PGx, and duplication evaluation in one stateless call.
func (s *Service) ReviewRegimen(ctx context.Context, req RegimenReviewRequest) (*RegimenReviewResponse, error) {
	if len(req.Medications) == 0 || len(req.Medications) > 50 {
		return nil, fmt.Errorf("%w: medications must contain between 1 and 50 items", ErrInvalidInput)
	}
	if len(req.Allergies) > 50 {
		return nil, fmt.Errorf("%w: allergies cannot exceed 50 items", ErrInvalidInput)
	}
	if len(req.Genotypes) > 25 {
		return nil, fmt.Errorf("%w: genotypes cannot exceed 25 items", ErrInvalidInput)
	}
	minRisk, ok := allergy.ParseRiskLevel(req.MinRiskLevel)
	if !ok {
		return nil, fmt.Errorf("%w: min_risk_level must be negligible, low, moderate, or high", ErrInvalidInput)
	}
	ver, err := s.activeVersionID(ctx)
	if err != nil {
		return nil, err
	}

	meds, medUnmapped, err := s.resolveMedicationInputs(ctx, ver, req.Medications)
	if err != nil {
		return nil, err
	}
	als, alUnmapped, err := s.resolveAllergyInputs(ctx, ver, req.Allergies)
	if err != nil {
		return nil, err
	}
	unmapped := slices.Concat(medUnmapped, alUnmapped)

	atcBySub, r1BySub, err := s.batchLoadClasses(ctx, meds, als)
	if err != nil {
		return nil, err
	}

	ruleset, err := s.getRuleset(ctx, ver)
	if err != nil {
		return nil, err
	}

	ddiMeds := buildDDIMedContexts(meds, atcBySub)
	dosingOrders := make([]dosing.MedicationOrder, 0, len(meds))
	pgxMeds := make([]pgx.MedicationContext, 0, len(meds))
	for _, m := range meds {
		dosingOrders = append(dosingOrders, dosing.MedicationOrder{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			Route:          m.Route,
			SubstanceUNIIs: m.UNIIs,
			Dose:           m.Dose,
		})
		pgxMeds = append(pgxMeds, pgx.MedicationContext{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			SubstanceUNIIs: m.UNIIs,
		})
	}

	res, err := regimen.Review(regimen.Input{
		DDIMeds:          ddiMeds,
		DosingOrders:     dosingOrders,
		AllergyMeds:      buildAllergyMedContexts(meds, r1BySub),
		PGxMeds:          pgxMeds,
		DuplicationMeds:  buildDuplicationMedContexts(meds, atcBySub),
		Allergies:        buildAllergyContexts(als, r1BySub),
		Genotypes:        req.Genotypes,
		Patient:          req.Patient,
		AllergyOpts:      allergy.Options{MinRiskLevel: minRisk},
		DDIRules:         ruleset.ddiRules,
		DosingRules:      ruleset.dosingRules,
		AllergyRules:     ruleset.allergyRules,
		PGxRules:         ruleset.pgxRules,
		DuplicationRules: ruleset.duplicationRules,
		Unmapped:         unmapped,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	unscreened, covSummary := summarizeCoverage(meds, medUnmapped)
	return &RegimenReviewResponse{
		DatasetVersion:        ver,
		EvaluatedAt:           time.Now().UTC(),
		IncompleteEvaluation:  res.IncompleteEvaluation || len(unscreened) > 0,
		UnmappedInputs:        res.UnmappedInputs,
		UnscreenedMedications: unscreened,
		CoverageSummary:       covSummary,
		PatientMetrics:        res.PatientMetrics,
		Summary:               res.Summary,
		Interactions:          res.Interactions,
		DosingAlerts:          res.DosingAlerts,
		AllergyAlerts:         res.AllergyAlerts,
		PGxAlerts:             res.PGxAlerts,
		DuplicationAlerts:     res.DuplicationAlerts,
		Disclaimer:            ClinicalDisclaimer,
	}, nil
}

func (s *Service) resolveMedicationInputs(ctx context.Context, ver string, inputs []MedicationInput) ([]resolvedMed, []ddi.UnmappedInput, error) {
	meds := make([]resolvedMed, 0, len(inputs))
	unmapped := []ddi.UnmappedInput{}

	for i, in := range inputs {
		sys, norm, badNDC := normalizeCodeInput(in.System, in.Code)
		if badNDC {
			unmapped = append(unmapped, ddi.UnmappedInput{Field: fmt.Sprintf("medications[%d]", i), System: sys, Code: in.Code, Reason: "invalid_ndc_format"})
			continue
		}
		matches, err := s.q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
			DatasetVersionID: ver,
			CodeSystem:       sys,
			CodeValue:        norm,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("resolve medication %s:%s: %w", sys, norm, err)
		}
		if len(matches) == 0 {
			unmapped = append(unmapped, ddi.UnmappedInput{Field: fmt.Sprintf("medications[%d]", i), System: sys, Code: in.Code, Reason: "code_not_found"})
			continue
		}
		rm, err := s.expandMatchesToMed(ctx, ver, sys+":"+in.Code, matches, in.Dose)
		if err != nil {
			return nil, nil, err
		}
		meds = append(meds, rm)
	}
	return meds, unmapped, nil
}

func (s *Service) expandMatchesToMed(ctx context.Context, ver, inputCode string, matches []sqlcgen.ResolveExternalCodeRow, dose *dosing.PrescribedDose) (resolvedMed, error) {
	for _, m := range matches {
		if m.EntityType != "clinical_drug" {
			continue
		}
		cd, err := s.q.GetClinicalDrugByID(ctx, sqlcgen.GetClinicalDrugByIDParams{ClinicalDrugID: m.EntityID, DatasetVersionID: ver})
		if err != nil {
			return resolvedMed{}, err
		}
		ings, err := s.q.GetClinicalDrugIngredients(ctx, m.EntityID)
		if err != nil {
			return resolvedMed{}, err
		}
		subIDs := make([]uuid.UUID, 0, len(ings))
		uniis := make([]string, 0, len(ings))
		ingRefs := make([]duplication.IngredientRef, 0, len(ings))
		covLevels := make([]string, 0, len(ings))
		for _, ing := range ings {
			subIDs = append(subIDs, ing.SubstanceID)
			covLevels = append(covLevels, ing.EffectiveCdsCoverage)
			if ing.SubstanceUnii.Valid {
				uniis = append(uniis, ing.SubstanceUnii.String)
			}
			ref := duplication.IngredientRef{
				UNII: ing.SubstanceUnii.String,
				INN:  ing.SubstanceInnName,
				Name: ing.SubstanceDisplayName,
			}
			// Expand salt -> parent moiety so moiety-level rules and exact duplication match salt forms.
			if ing.ParentMoietyID.Valid {
				subIDs = append(subIDs, ing.ParentMoietyID.UUID)
				if parent, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{
					SubstanceID:      ing.ParentMoietyID.UUID,
					DatasetVersionID: ver,
				}); err == nil {
					if parent.Unii.Valid {
						uniis = append(uniis, parent.Unii.String)
						ref.UNII = parent.Unii.String
					}
					if parent.InnName != "" {
						ref.INN = parent.InnName
					}
					if parent.DisplayName != "" {
						ref.Name = parent.DisplayName
					}
				}
			}
			ingRefs = append(ingRefs, ref)
		}
		return resolvedMed{
			InputCode:    inputCode,
			DisplayName:  cd.CanonicalName,
			Route:        cd.Route,
			SubstanceIDs: subIDs,
			UNIIs:        uniis,
			Ingredients:  ingRefs,
			Coverage:     aggregateCoverage(covLevels),
			Dose:         dose,
		}, nil
	}

	m := matches[0]
	sub, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{SubstanceID: m.EntityID, DatasetVersionID: ver})
	if err != nil {
		return resolvedMed{}, err
	}
	var uniis []string
	if sub.Unii.Valid {
		uniis = append(uniis, sub.Unii.String)
	}
	return resolvedMed{
		InputCode:    inputCode,
		DisplayName:  sub.DisplayName,
		Route:        "ORAL",
		SubstanceIDs: []uuid.UUID{sub.SubstanceID},
		UNIIs:        uniis,
		Ingredients: []duplication.IngredientRef{{
			UNII: sub.Unii.String,
			INN:  sub.InnName,
			Name: sub.DisplayName,
		}},
		Coverage: parseCoverageLevel(sub.CdsCoverage),
		Dose:     dose,
	}, nil
}

func (s *Service) resolveAllergyInputs(ctx context.Context, ver string, inputs []AllergyInput) ([]resolvedAllergy, []ddi.UnmappedInput, error) {
	out := make([]resolvedAllergy, 0, len(inputs))
	unmapped := []ddi.UnmappedInput{}

	for i, in := range inputs {
		sys, norm, badNDC := normalizeCodeInput(in.System, in.Code)
		if badNDC {
			unmapped = append(unmapped, ddi.UnmappedInput{Field: fmt.Sprintf("allergies[%d]", i), System: sys, Code: in.Code, Reason: "invalid_ndc_format"})
			continue
		}
		matches, err := s.q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
			DatasetVersionID: ver,
			CodeSystem:       sys,
			CodeValue:        norm,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("resolve allergy %s:%s: %w", sys, norm, err)
		}
		if len(matches) == 0 {
			unmapped = append(unmapped, ddi.UnmappedInput{Field: fmt.Sprintf("allergies[%d]", i), System: sys, Code: in.Code, Reason: "code_not_found"})
			continue
		}

		// Resolve substance directly or expand clinical drug -> active ingredients.
		added := false
		for _, m := range matches {
			if m.EntityType == "substance" {
				sub, err := s.q.GetSubstanceByID(ctx, sqlcgen.GetSubstanceByIDParams{SubstanceID: m.EntityID, DatasetVersionID: ver})
				if err != nil {
					return nil, nil, err
				}
				out = append(out, resolvedAllergy{
					InputCode:    sys + ":" + in.Code,
					AllergenName: sub.DisplayName,
					SubstanceID:  sub.SubstanceID,
					UNII:         sub.Unii.String,
					ReactionType: in.ReactionType,
				})
				added = true
				break
			}
		}
		if !added {
			for _, m := range matches {
				if m.EntityType == "clinical_drug" {
					ings, err := s.q.GetClinicalDrugIngredients(ctx, m.EntityID)
					if err != nil {
						return nil, nil, err
					}
					for _, ing := range ings {
						out = append(out, resolvedAllergy{
							InputCode:    sys + ":" + in.Code,
							AllergenName: ing.SubstanceDisplayName,
							SubstanceID:  ing.SubstanceID,
							UNII:         ing.SubstanceUnii.String,
							ReactionType: in.ReactionType,
						})
					}
					break
				}
			}
		}
	}
	return out, unmapped, nil
}

// batchLoadClasses fetches WHO_ATC and R1_SIDE_CHAIN classes for all substances in one query.
func (s *Service) batchLoadClasses(ctx context.Context, meds []resolvedMed, als []resolvedAllergy) (map[uuid.UUID][]string, map[uuid.UUID][]string, error) {
	idSet := map[uuid.UUID]struct{}{}
	for _, m := range meds {
		for _, id := range m.SubstanceIDs {
			idSet[id] = struct{}{}
		}
	}
	for _, a := range als {
		idSet[a.SubstanceID] = struct{}{}
	}

	atcBySub := map[uuid.UUID][]string{}
	r1BySub := map[uuid.UUID][]string{}
	if len(idSet) == 0 {
		return atcBySub, r1BySub, nil
	}

	ids := slices.Collect(maps.Keys(idSet))
	rows, err := s.q.GetClassesBySubstanceIDs(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("batch load substance classes: %w", err)
	}
	for _, row := range rows {
		switch row.System {
		case "WHO_ATC":
			atcBySub[row.SubstanceID] = append(atcBySub[row.SubstanceID], row.Code)
		case "R1_SIDE_CHAIN":
			r1BySub[row.SubstanceID] = append(r1BySub[row.SubstanceID], row.Code)
		}
	}
	return atcBySub, r1BySub, nil
}

func buildAllergyMedContexts(meds []resolvedMed, r1BySub map[uuid.UUID][]string) []allergy.MedicationContext {
	out := make([]allergy.MedicationContext, 0, len(meds))
	for _, m := range meds {
		r1Set := map[string]bool{}
		for _, sid := range m.SubstanceIDs {
			for _, g := range r1BySub[sid] {
				r1Set[g] = true
			}
		}
		out = append(out, allergy.MedicationContext{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			SubstanceUNIIs: m.UNIIs,
			R1Groups:       slices.Sorted(maps.Keys(r1Set)),
		})
	}
	return out
}

func buildAllergyContexts(als []resolvedAllergy, r1BySub map[uuid.UUID][]string) []allergy.AllergyContext {
	out := make([]allergy.AllergyContext, 0, len(als))
	for _, a := range als {
		out = append(out, allergy.AllergyContext{
			InputCode:     a.InputCode,
			AllergenName:  a.AllergenName,
			SubstanceUNII: a.UNII,
			R1Groups:      r1BySub[a.SubstanceID],
			ReactionType:  a.ReactionType,
		})
	}
	return out
}

func (s *Service) loadDDIRules(ctx context.Context, ver string) ([]ddi.Rule, error) {
	raw, err := s.q.ListInteractionRulesByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list interaction rules: %w", err)
	}
	rules := make([]ddi.Rule, 0, len(raw))
	for _, r := range raw {
		ms, cits, err := ddi.ParseRuleSpec(r.MatchSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse ddi rule %s: %w", r.RuleID, err)
		}
		rules = append(rules, ddi.Rule{
			RuleID:            r.RuleID,
			RuleKind:          r.RuleKind,
			Severity:          ddi.Severity(r.Severity),
			EvidenceLevel:     r.EvidenceLevel,
			MechanismCategory: r.MechanismCategory,
			Directionality:    r.Directionality,
			MatchSpec:         ms,
			ClinicalEffects:   r.ClinicalEffects,
			Management:        r.Management,
			Citations:         cits,
		})
	}
	return rules, nil
}

func (s *Service) loadDosingRules(ctx context.Context, ver string) ([]dosing.Rule, error) {
	raw, err := s.q.ListDosingRulesWithSubstanceByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list dosing rules: %w", err)
	}
	rules := make([]dosing.Rule, 0, len(raw))
	for _, r := range raw {
		spec, cits, err := dosing.ParseRuleSpec(r.RuleSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse dosing rule %s: %w", r.RuleID, err)
		}
		rules = append(rules, dosing.Rule{
			RuleID:          r.RuleID,
			SubstanceUNII:   r.SubstanceUnii.String,
			SubstanceName:   r.SubstanceDisplayName,
			Population:      r.Population,
			IndicationCode:  r.IndicationCode.String,
			IndicationLabel: r.IndicationLabel,
			Route:           r.Route,
			Spec:            spec,
			Citations:       cits,
		})
	}
	return rules, nil
}

func (s *Service) loadAllergyRules(ctx context.Context, ver string) ([]allergy.CrossReactivityRule, error) {
	raw, err := s.q.ListAllergyRulesByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list allergy rules: %w", err)
	}
	rules := make([]allergy.CrossReactivityRule, 0, len(raw))
	for _, r := range raw {
		cits, err := allergy.ParseCitations(r.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse allergy rule %s: %w", r.RuleID, err)
		}
		rules = append(rules, allergy.CrossReactivityRule{
			RuleID:            r.RuleID,
			AllergenGroupCode: r.AllergenGroupCode,
			TargetGroupCode:   r.TargetGroupCode,
			Mechanism:         r.Mechanism,
			RiskLevel:         allergy.RiskLevel(r.RiskLevel),
			Guidance:          r.Guidance,
			Citations:         cits,
		})
	}
	return rules, nil
}

func (s *Service) loadPGxRules(ctx context.Context, ver string) ([]pgx.Rule, error) {
	raw, err := s.q.ListPGxRulesWithSubstanceByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list pgx rules: %w", err)
	}
	rules := make([]pgx.Rule, 0, len(raw))
	for _, r := range raw {
		cits, err := pgx.ParseCitations(r.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse pgx rule %s: %w", r.RuleID, err)
		}
		rules = append(rules, pgx.Rule{
			RuleID:         r.RuleID,
			Gene:           r.Gene,
			Phenotype:      r.Phenotype,
			SubstanceUNII:  r.SubstanceUnii.String,
			SubstanceName:  r.SubstanceDisplayName,
			CPICLevel:      r.CpicLevel,
			Implications:   r.Implications,
			Recommendation: r.Recommendation,
			Citations:      cits,
		})
	}
	return rules, nil
}

// loadDuplicationRules parses compiled therapeutic duplication rules for one dataset snapshot.
func (s *Service) loadDuplicationRules(ctx context.Context, ver string) ([]duplication.Rule, error) {
	raw, err := s.q.ListDuplicationRulesByVersion(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("list duplication rules: %w", err)
	}
	rules := make([]duplication.Rule, 0, len(raw))
	for _, r := range raw {
		spec, cits, err := duplication.ParseRuleSpec(r.MatchSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("parse duplication rule %s: %w", r.RuleID, err)
		}
		rules = append(rules, duplication.Rule{
			RuleID:            r.RuleID,
			ClassLabel:        r.ClassLabel,
			Severity:          ddi.Severity(r.Severity),
			MaxAllowed:        int(r.MaxAllowed),
			MatchSpec:         spec,
			ClinicalRationale: r.ClinicalRationale,
			Management:        r.Management,
			Citations:         cits,
		})
	}
	return rules, nil
}

func (s *Service) getRuleset(ctx context.Context, ver string) (*compiledRuleset, error) {
	if s.rules == nil {
		return s.loadCompiledRuleset(ctx, ver)
	}
	return s.rules.GetOrLoad(ctx, ver, s.loadCompiledRuleset)
}

func (s *Service) loadCompiledRuleset(ctx context.Context, ver string) (*compiledRuleset, error) {
	ddiRules, err := s.loadDDIRules(ctx, ver)
	if err != nil {
		return nil, err
	}
	dosingRules, err := s.loadDosingRules(ctx, ver)
	if err != nil {
		return nil, err
	}
	allergyRules, err := s.loadAllergyRules(ctx, ver)
	if err != nil {
		return nil, err
	}
	pgxRules, err := s.loadPGxRules(ctx, ver)
	if err != nil {
		return nil, err
	}
	dupRules, err := s.loadDuplicationRules(ctx, ver)
	if err != nil {
		return nil, err
	}
	return &compiledRuleset{
		versionID:        ver,
		ddiRules:         ddiRules,
		dosingRules:      dosingRules,
		allergyRules:     allergyRules,
		pgxRules:         pgxRules,
		duplicationRules: dupRules,
	}, nil
}

// buildDuplicationMedContexts projects resolved medications and batched ATC classes into duplication inputs.
func buildDuplicationMedContexts(meds []resolvedMed, atcBySub map[uuid.UUID][]string) []duplication.MedicationContext {
	out := make([]duplication.MedicationContext, 0, len(meds))
	for _, m := range meds {
		atcSet := map[string]bool{}
		for _, sid := range m.SubstanceIDs {
			for _, code := range atcBySub[sid] {
				atcSet[code] = true
			}
		}
		out = append(out, duplication.MedicationContext{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			Route:          m.Route,
			Ingredients:    m.Ingredients,
			SubstanceUNIIs: m.UNIIs,
			ATCCodes:       slices.Sorted(maps.Keys(atcSet)),
		})
	}
	return out
}

func buildDDIMedContexts(meds []resolvedMed, atcBySub map[uuid.UUID][]string) []ddi.MedicationContext {
	out := make([]ddi.MedicationContext, 0, len(meds))
	for _, m := range meds {
		atcSet := map[string]bool{}
		for _, sid := range m.SubstanceIDs {
			for _, code := range atcBySub[sid] {
				atcSet[code] = true
			}
		}
		out = append(out, ddi.MedicationContext{
			InputCode:      m.InputCode,
			DisplayName:    m.DisplayName,
			Route:          m.Route,
			SubstanceUNIIs: m.UNIIs,
			ATCCodes:       slices.Sorted(maps.Keys(atcSet)),
		})
	}
	return out
}

func parseCoverageLevel(raw string) CoverageLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(CoverageFull):
		return CoverageFull
	case string(CoveragePartial):
		return CoveragePartial
	default:
		return CoverageCatalogOnly
	}
}

func aggregateCoverage(levels []string) CoverageLevel {
	if len(levels) == 0 {
		return CoverageCatalogOnly
	}
	hasFull := false
	hasCatalogOnly := false
	hasPartial := false
	for _, raw := range levels {
		switch parseCoverageLevel(raw) {
		case CoverageFull:
			hasFull = true
		case CoveragePartial:
			hasPartial = true
		default:
			hasCatalogOnly = true
		}
	}
	if hasPartial || (hasFull && hasCatalogOnly) {
		return CoveragePartial
	}
	if hasFull {
		return CoverageFull
	}
	return CoverageCatalogOnly
}

func summarizeCoverage(meds []resolvedMed, unmapped []ddi.UnmappedInput) ([]UnscreenedMedication, CoverageSummary) {
	unscreened := []UnscreenedMedication{}
	summary := CoverageSummary{UnmappedCount: len(unmapped)}
	for _, m := range meds {
		switch m.Coverage {
		case CoverageFull:
			summary.ScreenedCount++
		case CoveragePartial:
			summary.PartialCount++
			unscreened = append(unscreened, UnscreenedMedication{
				InputCode:   m.InputCode,
				DisplayName: m.DisplayName,
				Coverage:    CoveragePartial,
				Reason:      "combination_contains_unscreened_ingredient",
			})
		default:
			summary.CatalogOnlyCount++
			unscreened = append(unscreened, UnscreenedMedication{
				InputCode:   m.InputCode,
				DisplayName: m.DisplayName,
				Coverage:    CoverageCatalogOnly,
				Reason:      "drug_in_catalog_without_curated_cds_rules",
			})
		}
	}
	return unscreened, summary
}

func normalizeCodeInput(system, code string) (sys string, norm string, badNDC bool) {
	sys = strings.ToUpper(strings.TrimSpace(system))
	norm = strings.TrimSpace(code)
	if sys == "NDC" {
		n, err := terminology.NormalizeNDC(norm)
		if err != nil {
			return sys, norm, true
		}
		norm = n
	}
	return sys, norm, false
}
