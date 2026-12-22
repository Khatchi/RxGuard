package regimen

import (
	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
)

type Input struct {
	DDIMeds      []ddi.MedicationContext
	DosingOrders []dosing.MedicationOrder
	AllergyMeds  []allergy.MedicationContext
	PGxMeds      []pgx.MedicationContext
	Allergies    []allergy.AllergyContext
	Genotypes    []pgx.GenotypeInput
	Patient      *metrics.PatientInput
	AllergyOpts  allergy.Options
	DDIRules     []ddi.Rule
	DosingRules  []dosing.Rule
	AllergyRules []allergy.CrossReactivityRule
	PGxRules     []pgx.Rule
	Unmapped     []ddi.UnmappedInput
}

type Summary struct {
	HighestSeverity  ddi.Severity `json:"highest_severity"`
	InteractionCount int          `json:"interaction_count"`
	DosingAlertCount int          `json:"dosing_alert_count"`
	AllergyAlertCnt  int          `json:"allergy_alert_count"`
	PGxAlertCount    int          `json:"pgx_alert_count"`
}

type Result struct {
	IncompleteEvaluation bool                    `json:"incomplete_evaluation"`
	UnmappedInputs       []ddi.UnmappedInput     `json:"unmapped_inputs"`
	PatientMetrics       *metrics.PatientMetrics `json:"patient_metrics,omitempty"`
	Summary              Summary                 `json:"summary"`
	Interactions         []ddi.Alert             `json:"interactions"`
	DosingAlerts         []dosing.Alert          `json:"dosing_alerts"`
	AllergyAlerts        []allergy.Alert         `json:"allergy_alerts"`
	PGxAlerts            []pgx.Alert             `json:"pgx_alerts"`
}

// Review runs clinical metrics, DDI, dosing, allergy, and CPIC PGx engines deterministically with zero I/O.
func Review(in Input) (*Result, error) {
	var pm *metrics.PatientMetrics
	if in.Patient != nil {
		calc, err := metrics.Calculate(*in.Patient)
		if err != nil {
			return nil, err
		}
		pm = calc
	}

	unmapped := in.Unmapped
	if unmapped == nil {
		unmapped = []ddi.UnmappedInput{}
	}

	ddiRes := ddi.Evaluate(in.DDIMeds, in.DDIRules, unmapped)
	dosingRes := dosing.Evaluate(in.DosingOrders, pm, in.DosingRules, unmapped)
	allergyRes := allergy.Evaluate(in.AllergyMeds, in.Allergies, in.AllergyRules, unmapped, in.AllergyOpts)
	pgxRes := pgx.Evaluate(in.PGxMeds, in.Genotypes, in.PGxRules, unmapped)

	// Highest severity ignores severity="info" (rank 0), so negligible R1 reassurances keep "none".
	highest := ddi.SeverityNone
	for _, s := range []ddi.Severity{
		ddiRes.HighestSeverity,
		dosingRes.HighestSeverity,
		allergyRes.HighestSeverity,
		pgxRes.HighestSeverity,
	} {
		if ddi.SeverityRank(s) > ddi.SeverityRank(highest) {
			highest = s
		}
	}

	return &Result{
		IncompleteEvaluation: len(unmapped) > 0,
		UnmappedInputs:       unmapped,
		PatientMetrics:       pm,
		Summary: Summary{
			HighestSeverity:  highest,
			InteractionCount: ddiRes.TotalFound,
			DosingAlertCount: dosingRes.TotalFound,
			AllergyAlertCnt:  allergyRes.TotalFound,
			PGxAlertCount:    pgxRes.TotalFound,
		},
		Interactions:  ddiRes.Alerts,
		DosingAlerts:  dosingRes.Alerts,
		AllergyAlerts: allergyRes.Alerts,
		PGxAlerts:     pgxRes.Alerts,
	}, nil
}
