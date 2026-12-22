package etl

import (
	"context"
	"fmt"

	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

type VerificationReport struct {
	VersionID    string
	ChecksPassed int
	Checks       []string
}

// VerifySnapshot runs golden clinical safety assertions against a staged or active snapshot.
// Returning an error aborts atomic snapshot promotion so production data is never corrupted.
func VerifySnapshot(ctx context.Context, q *sqlcgen.Queries, versionID string) (*VerificationReport, error) {
	report := &VerificationReport{VersionID: versionID}

	// 1. Combination drug Amoxicillin/Clavulanate (RxCUI 617296) has >= 2 active ingredients.
	matches, err := q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
		DatasetVersionID: versionID,
		CodeSystem:       "RXNORM",
		CodeValue:        "617296",
	})
	if err != nil || len(matches) == 0 {
		return nil, fmt.Errorf("verify[combination_drug]: unable to resolve RXNORM 617296: %v", err)
	}
	ings, err := q.GetClinicalDrugIngredients(ctx, matches[0].EntityID)
	if err != nil || len(ings) < 2 {
		return nil, fmt.Errorf("verify[combination_drug]: expected >=2 ingredients for Augmentin, got %d (%v)", len(ings), err)
	}
	report.Checks = append(report.Checks, "combination_drug_augmentin_ingredients")

	// Load compiled DDI rules from staged snapshot.
	rawDDI, err := q.ListInteractionRulesByVersion(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("verify[ddi]: list rules: %w", err)
	}
	ddiRules := make([]ddi.Rule, 0, len(rawDDI))
	for _, r := range rawDDI {
		ms, cits, err := ddi.ParseRuleSpec(r.MatchSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("verify[ddi]: parse rule %s: %w", r.RuleID, err)
		}
		ddiRules = append(ddiRules, ddi.Rule{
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

	// 2. Clarithromycin + Simvastatin MUST trigger contraindicated CYP3A4 DDI.
	resCYP := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Clarithromycin", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
		{DisplayName: "Simvastatin", Route: "ORAL", SubstanceUNIIs: []string{"AGG2FN16EV"}, ATCCodes: []string{"C10AA01"}},
	}, ddiRules, nil)
	if resCYP.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[ddi_cyp3a4]: expected contraindicated for clarithromycin+simvastatin, got %q", resCYP.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_clarithromycin_simvastatin_contraindicated")

	// 3. Triple Whammy: Oral Ibuprofen triggers; Topical Diclofenac does NOT.
	resTW := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Lisinopril", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "HCTZ", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
		{DisplayName: "Ibuprofen", Route: "ORAL", SubstanceUNIIs: []string{"WK2XYI10QM"}, ATCCodes: []string{"M01AE01"}},
	}, ddiRules, nil)
	if resTW.TotalFound == 0 {
		return nil, fmt.Errorf("verify[ddi_triple_whammy]: oral ibuprofen failed to trigger Triple Whammy")
	}
	resTop := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Lisinopril", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "HCTZ", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
		{DisplayName: "Diclofenac Topical", Route: "TOPICAL", SubstanceUNIIs: []string{"144O8QL0L1"}, ATCCodes: []string{"M01AB05"}},
	}, ddiRules, nil)
	if resTop.TotalFound != 0 || resTop.HighestSeverity != ddi.SeverityNone {
		return nil, fmt.Errorf("verify[ddi_triple_whammy_topical]: topical diclofenac falsely triggered DDI")
	}
	report.Checks = append(report.Checks, "ddi_triple_whammy_route_specificity")

	// 4. Metformin MUST trigger contraindicated at eGFR 25.
	rawDose, err := q.ListDosingRulesWithSubstanceByVersion(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("verify[dosing]: list rules: %w", err)
	}
	doseRules := make([]dosing.Rule, 0, len(rawDose))
	for _, r := range rawDose {
		spec, cits, err := dosing.ParseRuleSpec(r.RuleSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("verify[dosing]: parse rule %s: %w", r.RuleID, err)
		}
		doseRules = append(doseRules, dosing.Rule{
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
	resMet := dosing.Evaluate(
		[]dosing.MedicationOrder{{DisplayName: "Metformin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"9100L32L2N"}}},
		&metrics.PatientMetrics{EGFR: &metrics.CalculatedMetric{Value: decimal.NewFromInt(25)}},
		doseRules,
		nil,
	)
	if resMet.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[dosing_metformin]: expected contraindicated at eGFR 25, got %q", resMet.HighestSeverity)
	}
	report.Checks = append(report.Checks, "dosing_metformin_egfr_contraindicated")

	// 5. Beta-lactam R1 cross-reactivity + SCAR escalation checks.
	rawAllergy, err := q.ListAllergyRulesByVersion(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("verify[allergy]: list rules: %w", err)
	}
	allergyRules := make([]allergy.CrossReactivityRule, 0, len(rawAllergy))
	for _, r := range rawAllergy {
		cits, err := allergy.ParseCitations(r.Citations)
		if err != nil {
			return nil, fmt.Errorf("verify[allergy]: parse citations %s: %w", r.RuleID, err)
		}
		allergyRules = append(allergyRules, allergy.CrossReactivityRule{
			RuleID:            r.RuleID,
			AllergenGroupCode: r.AllergenGroupCode,
			TargetGroupCode:   r.TargetGroupCode,
			Mechanism:         r.Mechanism,
			RiskLevel:         allergy.RiskLevel(r.RiskLevel),
			Guidance:          r.Guidance,
			Citations:         cits,
		})
	}

	amoxIgE := []allergy.AllergyContext{{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionIgEAnaphylaxis}}
	resCeph := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cephalexin", SubstanceUNIIs: []string{"OBN7UDS42Y"}, R1Groups: []string{"R1_AMINO_CEPHALOSPORIN_1G"}}}, amoxIgE, allergyRules, nil, allergy.Options{})
	if resCeph.TotalFound == 0 || resCeph.Alerts[0].RiskLevel != allergy.RiskHigh {
		return nil, fmt.Errorf("verify[allergy_r1_high]: expected high risk for Amoxicillin+Cephalexin")
	}
	resCef := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cefazolin", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}}}, amoxIgE, allergyRules, nil, allergy.Options{})
	if resCef.TotalFound == 0 || resCef.Alerts[0].RiskLevel != allergy.RiskNegligible || resCef.HighestSeverity != ddi.SeverityNone {
		return nil, fmt.Errorf("verify[allergy_r1_negligible]: expected negligible/info with highest_severity=none for Amoxicillin IgE+Cefazolin")
	}
	amoxSCAR := []allergy.AllergyContext{{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionSJSTEN}}
	resSCAR := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cefazolin", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}}}, amoxSCAR, allergyRules, nil, allergy.Options{})
	if resSCAR.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[allergy_scar_escalation]: SJS/TEN history MUST escalate Cefazolin to contraindicated")
	}
	report.Checks = append(report.Checks, "allergy_r1_cross_reactivity_and_scar_escalation")

	// 6. CPIC Level A PGx: CYP2C19 Poor Metabolizer + Clopidogrel MUST trigger contraindicated.
	rawPGx, err := q.ListPGxRulesWithSubstanceByVersion(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("verify[pgx]: list rules: %w", err)
	}
	pgxRules := make([]pgx.Rule, 0, len(rawPGx))
	for _, r := range rawPGx {
		cits, err := pgx.ParseCitations(r.Citations)
		if err != nil {
			return nil, fmt.Errorf("verify[pgx]: parse citations %s: %w", r.RuleID, err)
		}
		pgxRules = append(pgxRules, pgx.Rule{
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
	resPGx := pgx.Evaluate(
		[]pgx.MedicationContext{{DisplayName: "Clopidogrel 75 mg", SubstanceUNIIs: []string{"A74586SNO7"}}},
		[]pgx.GenotypeInput{{Gene: "CYP2C19", Phenotype: "PM"}},
		pgxRules,
		nil,
	)
	if resPGx.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[pgx_cyp2c19_clopidogrel]: expected contraindicated for CYP2C19 PM + Clopidogrel, got %q", resPGx.HighestSeverity)
	}
	report.Checks = append(report.Checks, "pgx_cyp2c19_pm_clopidogrel_contraindicated")

	// 7. Multi-region proof: Canadian DIN 02238682 (Plavix CA) resolves to Clopidogrel and country=CA filtering works.
	dinMatches, err := q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
		DatasetVersionID: versionID,
		CodeSystem:       "DIN",
		CodeValue:        "02238682",
	})
	if err != nil || len(dinMatches) == 0 {
		return nil, fmt.Errorf("verify[multiregion_din]: unable to resolve Health Canada DIN 02238682: %v", err)
	}
	caProds, err := q.GetProductsByClinicalDrug(ctx, sqlcgen.GetProductsByClinicalDrugParams{
		ClinicalDrugID:   dinMatches[0].EntityID,
		DatasetVersionID: versionID,
		CountryCode:      pgtype.Text{String: "CA", Valid: true},
	})
	if err != nil || len(caProds) == 0 {
		return nil, fmt.Errorf("verify[multiregion_ca_products]: expected >=1 CA product for Clopidogrel, got %d (%v)", len(caProds), err)
	}
	report.Checks = append(report.Checks, "multiregion_health_canada_din_resolution")

	report.ChecksPassed = len(report.Checks)
	return report, nil
}
