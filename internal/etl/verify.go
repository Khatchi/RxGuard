package etl

import (
	"context"
	"fmt"

	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/duplication"
	"github.com/Khatchi/rxguard/internal/domain/cds/metrics"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

// VerificationReport summarizes the named golden clinical and structural checks passed for a snapshot.
type VerificationReport struct {
	VersionID    string
	ChecksPassed int
	Checks       []string
}

// VerifySnapshot runs 30 golden clinical safety and structural integrity assertions against a staged
// or active snapshot. Returning an error aborts atomic snapshot promotion so bad data never reaches production.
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

	// 2. Salt-vs-base Basis of Strength linkage on Amlodipine Besylate (RxCUI 197361).
	amlMatches, err := q.ResolveExternalCode(ctx, sqlcgen.ResolveExternalCodeParams{
		DatasetVersionID: versionID,
		CodeSystem:       "RXNORM",
		CodeValue:        "197361",
	})
	if err != nil || len(amlMatches) == 0 {
		return nil, fmt.Errorf("verify[salt_basis_of_strength]: unable to resolve RXNORM 197361: %v", err)
	}
	amlIngs, err := q.GetClinicalDrugIngredients(ctx, amlMatches[0].EntityID)
	if err != nil || len(amlIngs) == 0 || !amlIngs[0].BasisOfStrengthSubstanceID.Valid || !amlIngs[0].ParentMoietyID.Valid {
		return nil, fmt.Errorf("verify[salt_basis_of_strength]: expected salt->moiety Basis of Strength for Amlodipine")
	}
	report.Checks = append(report.Checks, "salt_basis_of_strength_amlodipine")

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

	// 3. Clarithromycin + Simvastatin MUST trigger contraindicated CYP3A4 DDI.
	resCYP := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Clarithromycin", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
		{DisplayName: "Simvastatin", Route: "ORAL", SubstanceUNIIs: []string{"AGG2FN16EV"}, ATCCodes: []string{"C10AA01"}},
	}, ddiRules, nil)
	if resCYP.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[ddi_cyp3a4]: expected contraindicated for clarithromycin+simvastatin, got %q", resCYP.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_clarithromycin_simvastatin_contraindicated")

	// 4. Clarithromycin + Amlodipine MUST trigger major CYP3A4 hypotension/AKI DDI.
	resAmlDDI := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Clarithromycin", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
		{DisplayName: "Amlodipine", Route: "ORAL", SubstanceUNIIs: []string{"1J444QC288"}, ATCCodes: []string{"C08CA01"}},
	}, ddiRules, nil)
	if resAmlDDI.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[ddi_clarithromycin_amlodipine]: expected major, got %q", resAmlDDI.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_clarithromycin_amlodipine_major")

	// 5. Fluconazole + Warfarin MUST trigger major CYP2C9 bleeding DDI.
	resFluWarf := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Fluconazole", Route: "ORAL", SubstanceUNIIs: []string{"8VZV102JFY"}, ATCCodes: []string{"J02AC01"}},
		{DisplayName: "Warfarin", Route: "ORAL", SubstanceUNIIs: []string{"5Q7ZVV76EI"}, ATCCodes: []string{"B01AA03"}},
	}, ddiRules, nil)
	if resFluWarf.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[ddi_fluconazole_warfarin]: expected major, got %q", resFluWarf.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_fluconazole_warfarin_major")

	// 6. Omeprazole + Clopidogrel MUST trigger major CYP2C19 prodrug inhibition DDI.
	resOmeClop := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Omeprazole", Route: "ORAL", SubstanceUNIIs: []string{"KG60484QX9"}, ATCCodes: []string{"A02BC01"}},
		{DisplayName: "Clopidogrel", Route: "ORAL", SubstanceUNIIs: []string{"A74586SNO7"}, ATCCodes: []string{"B01AC04"}},
	}, ddiRules, nil)
	if resOmeClop.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[ddi_omeprazole_clopidogrel]: expected major, got %q", resOmeClop.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_omeprazole_clopidogrel_major")

	// 7. Clarithromycin + Fluconazole MUST trigger major additive QTc prolongation DDI.
	resQT := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Clarithromycin", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}, ATCCodes: []string{"J01FA09"}},
		{DisplayName: "Fluconazole", Route: "ORAL", SubstanceUNIIs: []string{"8VZV102JFY"}, ATCCodes: []string{"J02AC01"}},
	}, ddiRules, nil)
	if resQT.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[ddi_qt_prolongation]: expected major for clarithromycin+fluconazole, got %q", resQT.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_clarithromycin_fluconazole_qt_major")

	// 8. Triple Whammy: Oral Ibuprofen MUST trigger AKI alert.
	resTW := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Lisinopril", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "HCTZ", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
		{DisplayName: "Ibuprofen", Route: "ORAL", SubstanceUNIIs: []string{"WK2XYI10QM"}, ATCCodes: []string{"M01AE01"}},
	}, ddiRules, nil)
	if resTW.TotalFound == 0 {
		return nil, fmt.Errorf("verify[ddi_triple_whammy]: oral ibuprofen failed to trigger Triple Whammy")
	}
	report.Checks = append(report.Checks, "ddi_triple_whammy_oral_triggers")

	// 9. Triple Whammy route exclusion: Topical Diclofenac MUST NOT trigger.
	resTop := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Lisinopril", Route: "ORAL", SubstanceUNIIs: []string{"E7199S1YWR"}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "HCTZ", Route: "ORAL", SubstanceUNIIs: []string{"0J48LPH2TH"}, ATCCodes: []string{"C03AA03"}},
		{DisplayName: "Diclofenac Topical", Route: "TOPICAL", SubstanceUNIIs: []string{"144O8QL0L1"}, ATCCodes: []string{"M01AB05"}},
	}, ddiRules, nil)
	if resTop.TotalFound != 0 || resTop.HighestSeverity != ddi.SeverityNone {
		return nil, fmt.Errorf("verify[ddi_triple_whammy_topical]: topical diclofenac falsely triggered DDI")
	}
	report.Checks = append(report.Checks, "ddi_triple_whammy_topical_excluded")

	// 10. Vancomycin IV + Oral Ibuprofen triggers nephrotoxicity; Topical Diclofenac does NOT.
	resVancOral := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Vancomycin", Route: "INTRAVENOUS", SubstanceUNIIs: []string{"6Q205EH1VU"}, ATCCodes: []string{"J01XA01"}},
		{DisplayName: "Ibuprofen", Route: "ORAL", SubstanceUNIIs: []string{"WK2XYI10QM"}, ATCCodes: []string{"M01AE01"}},
	}, ddiRules, nil)
	resVancTop := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Vancomycin", Route: "INTRAVENOUS", SubstanceUNIIs: []string{"6Q205EH1VU"}, ATCCodes: []string{"J01XA01"}},
		{DisplayName: "Diclofenac Topical", Route: "TOPICAL", SubstanceUNIIs: []string{"144O8QL0L1"}, ATCCodes: []string{"M01AB05"}},
	}, ddiRules, nil)
	if resVancOral.HighestSeverity != ddi.SeverityMajor || resVancTop.TotalFound != 0 {
		return nil, fmt.Errorf("verify[ddi_vancomycin_nsaid]: oral=%q topical_count=%d", resVancOral.HighestSeverity, resVancTop.TotalFound)
	}
	report.Checks = append(report.Checks, "ddi_vancomycin_nsaid_route_specificity")

	// 11. Clopidogrel + Warfarin dual antithrombotic bleeding DDI.
	resClopWarf := ddi.Evaluate([]ddi.MedicationContext{
		{DisplayName: "Clopidogrel", Route: "ORAL", SubstanceUNIIs: []string{"A74586SNO7"}, ATCCodes: []string{"B01AC04"}},
		{DisplayName: "Warfarin", Route: "ORAL", SubstanceUNIIs: []string{"5Q7ZVV76EI"}, ATCCodes: []string{"B01AA03"}},
	}, ddiRules, nil)
	if resClopWarf.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[ddi_clopidogrel_warfarin]: expected major, got %q", resClopWarf.HighestSeverity)
	}
	report.Checks = append(report.Checks, "ddi_clopidogrel_warfarin_bleeding_major")

	// Load compiled dosing rules from staged snapshot.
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

	// 12. Metformin MUST trigger contraindicated at eGFR 25.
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

	// 13. Metformin 1000 mg BID (2000 mg/day) MUST trigger daily cap alert at eGFR 35 (cap 1000 mg/day).
	resMetCap := dosing.Evaluate(
		[]dosing.MedicationOrder{{
			DisplayName:    "Metformin 1000 mg",
			Route:          "ORAL",
			SubstanceUNIIs: []string{"9100L32L2N"},
			Dose:           &dosing.PrescribedDose{Value: decimal.NewFromInt(1000), UCUM: "mg", Frequency: "BID"},
		}},
		&metrics.PatientMetrics{EGFR: &metrics.CalculatedMetric{Value: decimal.NewFromInt(35)}},
		doseRules,
		nil,
	)
	if resMetCap.TotalFound < 2 || resMetCap.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[dosing_metformin_cap]: expected renal tier + daily ceiling at eGFR 35, got %+v", resMetCap)
	}
	report.Checks = append(report.Checks, "dosing_metformin_egfr_35_daily_cap")

	// 14. Clarithromycin MUST trigger major renal adjustment at CrCl 25.
	resClariDose := dosing.Evaluate(
		[]dosing.MedicationOrder{{DisplayName: "Clarithromycin 500 mg", Route: "ORAL", SubstanceUNIIs: []string{"H1250JIK0A"}}},
		&metrics.PatientMetrics{CrCl: &metrics.CalculatedMetric{Value: decimal.NewFromInt(25)}},
		doseRules,
		nil,
	)
	if resClariDose.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[dosing_clarithromycin]: expected major at CrCl 25, got %q", resClariDose.HighestSeverity)
	}
	report.Checks = append(report.Checks, "dosing_clarithromycin_crcl_25_adjust")

	// 15. Fluconazole MUST trigger moderate renal adjustment at CrCl 40.
	resFluDose := dosing.Evaluate(
		[]dosing.MedicationOrder{{DisplayName: "Fluconazole 200 mg", Route: "ORAL", SubstanceUNIIs: []string{"8VZV102JFY"}}},
		&metrics.PatientMetrics{CrCl: &metrics.CalculatedMetric{Value: decimal.NewFromInt(40)}},
		doseRules,
		nil,
	)
	if resFluDose.HighestSeverity != ddi.SeverityModerate {
		return nil, fmt.Errorf("verify[dosing_fluconazole]: expected moderate at CrCl 40, got %q", resFluDose.HighestSeverity)
	}
	report.Checks = append(report.Checks, "dosing_fluconazole_crcl_40_adjust")

	// 16. Amoxicillin MUST trigger major renal adjustment at CrCl 20.
	resAmoxDose := dosing.Evaluate(
		[]dosing.MedicationOrder{{DisplayName: "Amoxicillin 875 mg", Route: "ORAL", SubstanceUNIIs: []string{"804826J2HU"}}},
		&metrics.PatientMetrics{CrCl: &metrics.CalculatedMetric{Value: decimal.NewFromInt(20)}},
		doseRules,
		nil,
	)
	if resAmoxDose.HighestSeverity != ddi.SeverityMajor {
		return nil, fmt.Errorf("verify[dosing_amoxicillin]: expected major at CrCl 20, got %q", resAmoxDose.HighestSeverity)
	}
	report.Checks = append(report.Checks, "dosing_amoxicillin_crcl_20_adjust")

	// Load compiled allergy cross-reactivity rules.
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

	// 17. Amoxicillin IgE + Cephalexin MUST trigger high-risk R1 cross-reactivity.
	resCeph := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cephalexin", SubstanceUNIIs: []string{"OBN7UDS42Y"}, R1Groups: []string{"R1_AMINO_CEPHALOSPORIN_1G"}}}, amoxIgE, allergyRules, nil, allergy.Options{})
	if resCeph.TotalFound == 0 || resCeph.Alerts[0].RiskLevel != allergy.RiskHigh {
		return nil, fmt.Errorf("verify[allergy_r1_high]: expected high risk for Amoxicillin+Cephalexin")
	}
	report.Checks = append(report.Checks, "allergy_r1_amox_cephalexin_high")

	// 18. Amoxicillin IgE + Cefazolin MUST return negligible/info without raising highest_severity.
	resCef := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cefazolin", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}}}, amoxIgE, allergyRules, nil, allergy.Options{})
	if resCef.TotalFound == 0 || resCef.Alerts[0].RiskLevel != allergy.RiskNegligible || resCef.HighestSeverity != ddi.SeverityNone {
		return nil, fmt.Errorf("verify[allergy_r1_negligible]: expected negligible/info with highest_severity=none for Amoxicillin IgE+Cefazolin")
	}
	report.Checks = append(report.Checks, "allergy_r1_amox_cefazolin_negligible_info_only")

	// 19. SJS/TEN history MUST escalate Cefazolin to contraindicated (SCAR safety rule).
	amoxSCAR := []allergy.AllergyContext{{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: allergy.ReactionSJSTEN}}
	resSCAR := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Cefazolin", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}}}, amoxSCAR, allergyRules, nil, allergy.Options{})
	if resSCAR.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[allergy_scar_escalation]: SJS/TEN history MUST escalate Cefazolin to contraindicated")
	}
	report.Checks = append(report.Checks, "allergy_scar_sjs_ten_mandatory_escalation")

	// 20. Ceftazidime + Aztreonam shared R1 side chain MUST trigger high-risk cross-reactivity.
	ceftazIgE := []allergy.AllergyContext{{AllergenName: "Ceftazidime", SubstanceUNII: "9M416Z9QNR", R1Groups: []string{"R1_CEFTAZIDIME_AZTREONAM_SHARED"}, ReactionType: allergy.ReactionIgEUrticaria}}
	resAztreo := allergy.Evaluate([]allergy.MedicationContext{{DisplayName: "Aztreonam", SubstanceUNIIs: []string{"G2B4VE5GH8"}, R1Groups: []string{"R1_MONOBACTAM"}}}, ceftazIgE, allergyRules, nil, allergy.Options{})
	if resAztreo.TotalFound == 0 || resAztreo.Alerts[0].RiskLevel != allergy.RiskHigh {
		return nil, fmt.Errorf("verify[allergy_ceftazidime_aztreonam]: expected high risk for Ceftazidime+Aztreonam shared R1")
	}
	report.Checks = append(report.Checks, "allergy_r1_ceftazidime_aztreonam_shared_high")

	// Load compiled CPIC PGx rules.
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

	// 21. CPIC Level A PGx: CYP2C19 Poor Metabolizer + Clopidogrel MUST trigger contraindicated.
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

	// 22. CPIC Level A PGx: SLCO1B1 Poor Function + Simvastatin MUST trigger contraindicated.
	resStatPGx := pgx.Evaluate(
		[]pgx.MedicationContext{{DisplayName: "Simvastatin 40 mg", SubstanceUNIIs: []string{"AGG2FN16EV"}}},
		[]pgx.GenotypeInput{{Gene: "SLCO1B1", Phenotype: "PF"}},
		pgxRules,
		nil,
	)
	if resStatPGx.HighestSeverity != ddi.SeverityContraindicated {
		return nil, fmt.Errorf("verify[pgx_slco1b1_simvastatin]: expected contraindicated for SLCO1B1 PF + Simvastatin, got %q", resStatPGx.HighestSeverity)
	}
	report.Checks = append(report.Checks, "pgx_slco1b1_pf_simvastatin_contraindicated")

	// 23. CPIC Level A PGx: CYP2C9 Poor Metabolizer + Ibuprofen MUST trigger major alert.
	resIbuPGx := pgx.Evaluate(
		[]pgx.MedicationContext{{DisplayName: "Ibuprofen 400 mg", SubstanceUNIIs: []string{"WK2XYI10QM"}}},
		[]pgx.GenotypeInput{{Gene: "CYP2C9", Phenotype: "PM"}},
		pgxRules,
		nil,
	)
	if resIbuPGx.TotalFound == 0 || resIbuPGx.HighestSeverity == ddi.SeverityNone {
		return nil, fmt.Errorf("verify[pgx_cyp2c9_ibuprofen]: expected alert for CYP2C9 PM + Ibuprofen, got %+v", resIbuPGx)
	}
	report.Checks = append(report.Checks, "pgx_cyp2c9_pm_ibuprofen_alert")

	// 24. Multi-region proof: Canadian DIN 02238682 (Plavix CA) resolves to Clopidogrel and country=CA filtering works.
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

	// 25. Snapshot structural rule floor: confirm expanded rule packs loaded cleanly without truncation.
	if len(ddiRules) < 15 || len(doseRules) < 10 || len(allergyRules) < 10 || len(pgxRules) < 8 {
		return nil, fmt.Errorf("verify[rule_pack_floor]: expected ddi>=15 dosing>=10 allergy>=10 pgx>=8, got ddi=%d dosing=%d allergy=%d pgx=%d",
			len(ddiRules), len(doseRules), len(allergyRules), len(pgxRules))
	}
	report.Checks = append(report.Checks, "snapshot_rule_pack_minimum_floors")

	// Load compiled therapeutic duplication rules from staged snapshot.
	rawDup, err := q.ListDuplicationRulesByVersion(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("verify[duplication]: list rules: %w", err)
	}
	dupRules := make([]duplication.Rule, 0, len(rawDup))
	for _, r := range rawDup {
		spec, cits, err := duplication.ParseRuleSpec(r.MatchSpec, r.Citations)
		if err != nil {
			return nil, fmt.Errorf("verify[duplication]: parse rule %s: %w", r.RuleID, err)
		}
		dupRules = append(dupRules, duplication.Rule{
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

	// 26. Therapeutic duplication rule floor: confirm >= 12 core outpatient classes loaded cleanly.
	if len(dupRules) < 12 {
		return nil, fmt.Errorf("verify[duplication_floor]: expected >=12 duplication rules, got %d", len(dupRules))
	}
	report.Checks = append(report.Checks, "duplication_rules_minimum_floor")

	// 27. Exact combination active-ingredient duplication: Augmentin + Amoxicillin MUST trigger major.
	resExactDup := duplication.Evaluate([]duplication.MedicationContext{
		{
			DisplayName: "Amoxicillin 875 mg / Clavulanate 125 mg Oral Tablet",
			Route:       "ORAL",
			Ingredients: []duplication.IngredientRef{
				{UNII: "804826J2HU", INN: "amoxicillin", Name: "Amoxicillin"},
				{UNII: "23521W1S24", INN: "clavulanic acid", Name: "Clavulanic Acid"},
			},
		},
		{
			DisplayName: "Amoxicillin 500 mg Oral Capsule",
			Route:       "ORAL",
			Ingredients: []duplication.IngredientRef{{UNII: "804826J2HU", INN: "amoxicillin", Name: "Amoxicillin"}},
		},
	}, dupRules, nil)
	if resExactDup.HighestSeverity != ddi.SeverityMajor || resExactDup.TotalFound != 1 || resExactDup.Alerts[0].DuplicationType != duplication.TypeExactIngredient {
		return nil, fmt.Errorf("verify[duplication_exact_combo]: expected 1 major exact alert for Augmentin+Amoxicillin, got %+v", resExactDup)
	}
	report.Checks = append(report.Checks, "duplication_exact_augmentin_amoxicillin_major")

	// 28. Dual RAAS blockade (Lisinopril + Losartan) MUST trigger contraindicated class duplication.
	resDualRAAS := duplication.Evaluate([]duplication.MedicationContext{
		{DisplayName: "Lisinopril 10 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "E7199S1YWR", INN: "lisinopril", Name: "Lisinopril"}}, ATCCodes: []string{"C09AA03"}},
		{DisplayName: "Losartan 50 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{INN: "losartan", Name: "Losartan"}}},
	}, dupRules, nil)
	if resDualRAAS.HighestSeverity != ddi.SeverityContraindicated || resDualRAAS.TotalFound != 1 {
		return nil, fmt.Errorf("verify[duplication_dual_raas]: expected contraindicated dual RAAS alert, got %+v", resDualRAAS)
	}
	report.Checks = append(report.Checks, "duplication_class_dual_raas_contraindicated")

	// 29. Systemic NSAID class duplication triggers on oral Ibuprofen+Naproxen but excludes topical Diclofenac.
	resNSAIDOral := duplication.Evaluate([]duplication.MedicationContext{
		{DisplayName: "Ibuprofen 400 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "WK2XYI10QM", INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Naproxen 500 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{INN: "naproxen", Name: "Naproxen"}}},
	}, dupRules, nil)
	resNSAIDTop := duplication.Evaluate([]duplication.MedicationContext{
		{DisplayName: "Ibuprofen 400 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "WK2XYI10QM", INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Diclofenac Topical Gel", Route: "TOPICAL", Ingredients: []duplication.IngredientRef{{UNII: "144O8QL0L1", INN: "diclofenac", Name: "Diclofenac"}}, ATCCodes: []string{"M01AB05"}},
	}, dupRules, nil)
	if resNSAIDOral.HighestSeverity != ddi.SeverityMajor || resNSAIDTop.TotalFound != 0 {
		return nil, fmt.Errorf("verify[duplication_nsaid_route]: oral=%q topical_count=%d", resNSAIDOral.HighestSeverity, resNSAIDTop.TotalFound)
	}
	report.Checks = append(report.Checks, "duplication_class_nsaid_route_specificity")

	// 30. Alert-fatigue hygiene: duplicate oral Ibuprofen emits exact alert only (no redundant class spam).
	resNoSpam := duplication.Evaluate([]duplication.MedicationContext{
		{DisplayName: "Ibuprofen 200 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "WK2XYI10QM", INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
		{DisplayName: "Ibuprofen 600 mg", Route: "ORAL", Ingredients: []duplication.IngredientRef{{UNII: "WK2XYI10QM", INN: "ibuprofen", Name: "Ibuprofen"}}, ATCCodes: []string{"M01AE01"}},
	}, dupRules, nil)
	if resNoSpam.TotalFound != 1 || resNoSpam.Alerts[0].DuplicationType != duplication.TypeExactIngredient {
		return nil, fmt.Errorf("verify[duplication_no_spam]: expected 1 exact alert only, got %+v", resNoSpam)
	}
	report.Checks = append(report.Checks, "duplication_no_redundant_exact_plus_class_spam")

	report.ChecksPassed = len(report.Checks)
	return report, nil
}
