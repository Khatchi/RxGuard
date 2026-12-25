package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Khatchi/rxguard/pkg/rxguard"
)

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func fprintf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func fprintln(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

func printSearchTable(w io.Writer, res *rxguard.SearchResult) {
	fprintf(w, "Dataset: %s  (showing %d results)\n\n", res.DatasetVersion, res.Count)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fprintln(tw, "RXCUI\tCANONICAL NAME\tFORM\tROUTE\tCLINICAL DRUG ID")
	for _, it := range res.Items {
		rxcui := it.RxCUI
		if rxcui == "" {
			rxcui = "-"
		}
		fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", rxcui, it.CanonicalName, it.DosageForm, it.Route, it.ClinicalDrugID)
	}
	_ = tw.Flush()
}

func printDrugDetail(w io.Writer, d *rxguard.DrugDetail) {
	fprintf(w, "Drug:        %s\n", d.CanonicalName)
	fprintf(w, "Drug ID:     %s\n", d.ClinicalDrugID)
	if d.RxCUI != "" {
		fprintf(w, "RxCUI:       %s\n", d.RxCUI)
	}
	fprintf(w, "Form/Route:  %s / %s (combination=%t)\n", d.DosageForm, d.Route, d.IsCombination)
	fprintf(w, "Dataset:     %s\n", d.DatasetVersion)

	if len(d.Ingredients) > 0 {
		fprintln(w, "\nIngredients:")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fprintln(tw, "NAME\tUNII\tSTRENGTH\tCOVERAGE\tSUBSTANCE ID")
		for _, ing := range d.Ingredients {
			strength := fmt.Sprintf("%s %s / %s %s", ing.NumeratorValue, ing.NumeratorUCUM, ing.DenominatorValue, ing.DenominatorUCUM)
			fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", ing.DisplayName, dashIfEmpty(ing.UNII), strength, ing.CDSCoverage, ing.SubstanceID)
		}
		_ = tw.Flush()
	}

	if len(d.Products) > 0 {
		fprintf(w, "\nMarketed Products (%d shown):\n", len(d.Products))
		printProductsTable(w, d.Products)
	}
}

func printProductsTable(w io.Writer, items []rxguard.ProductDetail) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fprintln(tw, "COUNTRY\tBRAND\tGENERIC\tAGENCY\tPACKAGES")
	for _, p := range items {
		pkgs := make([]string, 0, len(p.Packages))
		for _, pk := range p.Packages {
			pkgs = append(pkgs, pk.CodeSystem+":"+pk.PackageCode)
		}
		fprintf(tw, "%s\t%s\t%t\t%s\t%s\n", p.CountryCode, p.BrandName, p.IsGeneric, p.RegulatoryAgency, dashIfEmpty(strings.Join(pkgs, ", ")))
	}
	_ = tw.Flush()
}

func printSubstanceDetail(w io.Writer, s *rxguard.SubstanceDetail) {
	fprintf(w, "Substance:   %s (%s)\n", s.DisplayName, s.INNName)
	fprintf(w, "ID:          %s\n", s.SubstanceID)
	fprintf(w, "UNII / CAS:  %s / %s\n", dashIfEmpty(s.UNII), dashIfEmpty(s.CASNumber))
	fprintf(w, "Type:        %s (cds_coverage=%s)\n", s.SubstanceType, s.CDSCoverage)
	if len(s.Classes) > 0 {
		fprintln(w, "\nClasses:")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fprintln(tw, "SYSTEM\tCODE\tNAME")
		for _, c := range s.Classes {
			fprintf(tw, "%s\t%s\t%s\n", c.System, c.Code, c.Name)
		}
		_ = tw.Flush()
	}
}

func printResolveResult(w io.Writer, res *rxguard.ResolveResult) {
	fprintf(w, "Dataset: %s  (resolved=%d, unmapped=%d)\n\n", res.DatasetVersion, len(res.Resolved), len(res.Unmapped))
	if len(res.Resolved) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fprintln(tw, "SYSTEM\tINPUT\tNORMALIZED\tENTITY TYPE\tENTITY ID")
		for _, r := range res.Resolved {
			for _, m := range r.Matches {
				fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.System, r.InputCode, r.NormalizedCode, m.EntityType, m.EntityID)
			}
		}
		_ = tw.Flush()
	}
	if len(res.Unmapped) > 0 {
		fprintln(w, "\nUnmapped Codes:")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fprintln(tw, "FIELD\tSYSTEM\tCODE\tREASON")
		for _, u := range res.Unmapped {
			fprintf(tw, "%s\t%s\t%s\t%s\n", u.Field, u.System, u.Code, u.Reason)
		}
		_ = tw.Flush()
	}
}

func printPatientMetrics(w io.Writer, m *rxguard.PatientMetrics, mode string) {
	fprintf(w, "Clinical Metrics (%s)\n", mode)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fprintf(tw, "ABW:\t%s kg\n", m.ABWKg)
	fprintf(tw, "IBW (Devine):\t%s kg\n", m.IBWKg)
	fprintf(tw, "AdjBW (40%%):\t%s kg\n", m.AdjBWKg)
	fprintf(tw, "BSA (Mosteller):\t%s m2\n", m.BSAM2)
	if m.CrCl != nil {
		fprintf(tw, "CrCl:\t%s %s\t(%s)\n", m.CrCl.Value, m.CrCl.Unit, m.CrCl.Formula)
	}
	if m.EGFR != nil {
		fprintf(tw, "eGFR:\t%s %s\t(%s)\n", m.EGFR.Value, m.EGFR.Unit, m.EGFR.Formula)
	}
	_ = tw.Flush()
	for _, warn := range m.Warnings {
		fprintf(w, "Warning: %s\n", warn)
	}
}

func printCoverageBanner(w io.Writer, ver string, incomplete bool, cov rxguard.CoverageSummary, unmapped []rxguard.UnmappedInput, unscreened []rxguard.UnscreenedMedication) {
	fprintf(w, "Dataset:     %s\n", ver)
	fprintf(w, "Coverage:    screened=%d partial=%d catalog_only=%d unmapped=%d (incomplete=%t)\n",
		cov.ScreenedCount, cov.PartialCount, cov.CatalogOnlyCount, cov.UnmappedCount, incomplete)
	for _, u := range unmapped {
		fprintf(w, "  [UNMAPPED]   %s:%s (%s)\n", u.System, u.Code, u.Reason)
	}
	for _, us := range unscreened {
		fprintf(w, "  [UNSCREENED] %s (%s — %s)\n", us.DisplayName, us.Coverage, us.Reason)
	}
}

func printRegimenReview(w io.Writer, res *rxguard.RegimenReviewResponse) {
	fprintf(w, "Highest Severity: %s\n", strings.ToUpper(res.Summary.HighestSeverity))
	printCoverageBanner(w, res.DatasetVersion, res.IncompleteEvaluation, res.CoverageSummary, res.UnmappedInputs, res.UnscreenedMedications)
	if res.PatientMetrics != nil {
		fprintln(w)
		printPatientMetrics(w, res.PatientMetrics, "server")
	}

	if len(res.Interactions) > 0 {
		fprintf(w, "\nInteractions (%d):\n", len(res.Interactions))
		for _, a := range res.Interactions {
			fprintf(w, "  [%s] %s (%s): %s\n", strings.ToUpper(a.Severity), a.RuleID, strings.Join(a.InvolvedDrugs, " + "), a.Management)
		}
	}
	if len(res.DosingAlerts) > 0 {
		fprintf(w, "\nDosing Alerts (%d):\n", len(res.DosingAlerts))
		for _, a := range res.DosingAlerts {
			fprintf(w, "  [%s] %s (%s — %s): %s\n", strings.ToUpper(a.Severity), a.RuleID, a.DrugName, a.Category, a.Guidance)
		}
	}
	if len(res.AllergyAlerts) > 0 {
		fprintf(w, "\nAllergy Alerts (%d):\n", len(res.AllergyAlerts))
		for _, a := range res.AllergyAlerts {
			fprintf(w, "  [%s / risk=%s] %s (%s -> %s): %s\n", strings.ToUpper(a.Severity), a.RiskLevel, a.RuleID, a.AllergenName, a.DrugName, a.Guidance)
		}
	}
	if len(res.PGxAlerts) > 0 {
		fprintf(w, "\nPharmacogenomics Alerts (%d):\n", len(res.PGxAlerts))
		for _, a := range res.PGxAlerts {
			fprintf(w, "  [%s] %s (%s %s + %s): %s\n", strings.ToUpper(a.Severity), a.RuleID, a.Gene, a.Phenotype, a.DrugName, a.Recommendation)
		}
	}
	if len(res.DuplicationAlerts) > 0 {
		fprintf(w, "\nTherapeutic Duplication Alerts (%d):\n", len(res.DuplicationAlerts))
		for _, a := range res.DuplicationAlerts {
			fprintf(w, "  [%s / %s] %s (%s): %s\n", strings.ToUpper(a.Severity), a.DuplicationType, a.RuleID, strings.Join(a.InvolvedDrugs, " + "), a.Management)
		}
	}
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
