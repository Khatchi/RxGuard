package allergy

import (
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

func sampleR1Rules() []CrossReactivityRule {
	return []CrossReactivityRule{
		{
			RuleID:            "ALLERGY-BLACTAM-R1-AMOX-CEPHALEXIN",
			AllergenGroupCode: "R1_AMINO_PENICILLIN",
			TargetGroupCode:   "R1_AMINO_CEPHALOSPORIN_1G",
			Mechanism:         "R1_SIDE_CHAIN",
			RiskLevel:         RiskHigh,
			Guidance:          "Shared R1 side chain; avoid cephalexin.",
		},
		{
			RuleID:            "ALLERGY-BLACTAM-R1-AMOX-CEFAZOLIN",
			AllergenGroupCode: "R1_AMINO_PENICILLIN",
			TargetGroupCode:   "R1_CEFAZOLIN_UNIQUE",
			Mechanism:         "R1_SIDE_CHAIN",
			RiskLevel:         RiskNegligible,
			Guidance:          "Dissimilar R1 side chain; negligible cross-reactivity.",
		},
	}
}

func TestEvaluate_CombinationDrugExactMatch(t *testing.T) {
	allergies := []AllergyContext{
		{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: ReactionIgEAnaphylaxis},
	}
	meds := []MedicationContext{
		{DisplayName: "Amoxicillin 875 mg / Clavulanate 125 mg", SubstanceUNIIs: []string{"804826J2HU", "23521W1S24"}, R1Groups: []string{"R1_AMINO_PENICILLIN"}},
	}

	res := Evaluate(meds, allergies, sampleR1Rules(), nil, Options{})
	if res.HighestSeverity != ddi.SeverityContraindicated || res.TotalFound != 1 || res.Alerts[0].Mechanism != "EXACT_MOIETY" {
		t.Fatalf("expected EXACT_MOIETY contraindicated alert for Augmentin, got %+v", res)
	}
}

func TestEvaluate_R1CrossReactivity_CephalexinHigh_CefazolinNegligibleInfo(t *testing.T) {
	allergies := []AllergyContext{
		{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: ReactionIgEAnaphylaxis},
	}

	// 1. Cefazolin alone -> returns explicit info/negligible alert, highest_severity stays "none".
	cefazolinOnly := []MedicationContext{
		{DisplayName: "Cefazolin 1000 mg IV", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}},
	}
	resCef := Evaluate(cefazolinOnly, allergies, sampleR1Rules(), nil, Options{})
	if resCef.TotalFound != 1 {
		t.Fatalf("expected 1 negligible info alert by default, got %+v", resCef)
	}
	if resCef.Alerts[0].RiskLevel != RiskNegligible || resCef.Alerts[0].Severity != SeverityInfo {
		t.Fatalf("expected risk=negligible severity=info, got %+v", resCef.Alerts[0])
	}
	if resCef.HighestSeverity != ddi.SeverityNone {
		t.Fatalf("negligible finding must NOT elevate highest_severity above none, got %q", resCef.HighestSeverity)
	}

	// 2. Client filtering with min_risk_level=low suppresses negligible finding.
	resFiltered := Evaluate(cefazolinOnly, allergies, sampleR1Rules(), nil, Options{MinRiskLevel: RiskLow})
	if resFiltered.TotalFound != 0 || resFiltered.HighestSeverity != ddi.SeverityNone {
		t.Fatalf("expected negligible alert filtered out at min_risk_level=low, got %+v", resFiltered)
	}

	// 3. Cephalexin -> high risk, contraindicated for IgE anaphylaxis.
	cephalexin := []MedicationContext{
		{DisplayName: "Cephalexin 500 mg", SubstanceUNIIs: []string{"OBN7UDS42Y"}, R1Groups: []string{"R1_AMINO_CEPHALOSPORIN_1G"}},
	}
	resCeph := Evaluate(cephalexin, allergies, sampleR1Rules(), nil, Options{})
	if resCeph.HighestSeverity != ddi.SeverityContraindicated || resCeph.Alerts[0].RiskLevel != RiskHigh {
		t.Fatalf("expected high/contraindicated for cephalexin + amox anaphylaxis, got %+v", resCeph)
	}
}

func TestEvaluate_SevereDelayedSCAR_NeverNegligible_AlwaysEscalates(t *testing.T) {
	// Clinical constraint (1): SJS/TEN or DRESS history MUST escalate Cefazolin instead of returning negligible.
	for _, rt := range []ReactionType{ReactionDelayedSCAR, ReactionSJSTEN, ReactionDRESS} {
		allergies := []AllergyContext{
			{AllergenName: "Amoxicillin", SubstanceUNII: "804826J2HU", R1Groups: []string{"R1_AMINO_PENICILLIN"}, ReactionType: rt},
		}
		cefazolin := []MedicationContext{
			{DisplayName: "Cefazolin 1000 mg IV", SubstanceUNIIs: []string{"IHS69L0Y4T"}, R1Groups: []string{"R1_CEFAZOLIN_UNIQUE"}},
		}

		res := Evaluate(cefazolin, allergies, sampleR1Rules(), nil, Options{})
		if res.TotalFound != 1 {
			t.Fatalf("[%s] expected 1 escalated alert, got %+v", rt, res)
		}
		if res.HighestSeverity != ddi.SeverityContraindicated || res.Alerts[0].RiskLevel != RiskHigh {
			t.Fatalf("[%s] SCAR history MUST escalate to contraindicated/high, got %+v", rt, res.Alerts[0])
		}
		if res.Alerts[0].Mechanism != "SEVERE_DELAYED_CLASS_ESCALATION" {
			t.Fatalf("[%s] unexpected mechanism: %q", rt, res.Alerts[0].Mechanism)
		}
	}
}
