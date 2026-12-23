package etl

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

type BulkSubstanceRow struct {
	SubstanceID      uuid.UUID
	DatasetVersionID string
	UNII             *string
	CASNumber        *string
	InChIKey         *string
	INNName          string
	DisplayName      string
	SubstanceType    string
	ParentMoietyID   *uuid.UUID
	MolecularFormula *string
	MolecularWeight  *decimal.Decimal
	PKProfile        []byte
	ClinicalFlags    []byte
	CDSCoverage      string
	Provenance       []byte
}

type BulkPharmClassRow struct {
	ClassID          uuid.UUID
	DatasetVersionID string
	System           string
	Code             string
	Name             string
	ParentClassID    *uuid.UUID
}

type BulkSubstanceClassRow struct {
	SubstanceID uuid.UUID
	ClassID     uuid.UUID
}

type BulkClinicalDrugRow struct {
	ClinicalDrugID   uuid.UUID
	DatasetVersionID string
	RxCUI            *string
	CanonicalName    string
	DosageForm       string
	Route            string
	IsCombination    bool
	Provenance       []byte
	SearchDocument   string
}

type BulkIngredientRow struct {
	ClinicalDrugID             uuid.UUID
	SubstanceID                uuid.UUID
	BasisOfStrengthSubstanceID *uuid.UUID
	NumeratorValue             decimal.Decimal
	NumeratorUCUM              string
	DenominatorValue           decimal.Decimal
	DenominatorUCUM            string
}

type BulkProductRow struct {
	ProductID         uuid.UUID
	DatasetVersionID  string
	ClinicalDrugID    uuid.UUID
	CountryCode       string
	BrandName         string
	IsGeneric         bool
	ManufacturerName  *string
	RegulatoryAgency  string
	MarketingStatus   string
	ApprovalNumber    *string
	ApprovalDate      *time.Time
	ImprintData       []byte
	MonographSections []byte
	Provenance        []byte
}

type BulkPackageRow struct {
	PackageID          uuid.UUID
	ProductID          uuid.UUID
	CodeSystem         string
	PackageCode        string
	RawCode            string
	PackageDescription *string
}

type BulkExternalCodeRow struct {
	DatasetVersionID string
	CodeSystem       string
	CodeValue        string
	EntityType       string
	EntityID         uuid.UUID
	IsPrimary        bool
}

// CopySubstances bulk-loads substances via PostgreSQL COPY protocol for high-throughput snapshots.
func CopySubstances(ctx context.Context, tx pgx.Tx, rows []BulkSubstanceRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{
		"substance_id", "dataset_version_id", "unii", "cas_number", "inchikey",
		"inn_name", "display_name", "substance_type", "parent_moiety_id",
		"molecular_formula", "molecular_weight", "pk_profile", "clinical_flags",
		"cds_coverage", "provenance",
	}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		cov := r.CDSCoverage
		if cov == "" {
			cov = "catalog_only"
		}
		return []any{
			r.SubstanceID, r.DatasetVersionID, r.UNII, r.CASNumber, r.InChIKey,
			r.INNName, r.DisplayName, r.SubstanceType, r.ParentMoietyID,
			r.MolecularFormula, r.MolecularWeight, defaultJSON(r.PKProfile), defaultJSON(r.ClinicalFlags),
			cov, defaultJSON(r.Provenance),
		}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"substances"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy substances: %w", err)
	}
	return n, nil
}

func CopyPharmClasses(ctx context.Context, tx pgx.Tx, rows []BulkPharmClassRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{"class_id", "dataset_version_id", "system", "code", "name", "parent_class_id"}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{r.ClassID, r.DatasetVersionID, r.System, r.Code, r.Name, r.ParentClassID}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"pharm_classes"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy pharm_classes: %w", err)
	}
	return n, nil
}

func CopySubstanceClasses(ctx context.Context, tx pgx.Tx, rows []BulkSubstanceClassRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{"substance_id", "class_id"}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{r.SubstanceID, r.ClassID}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"substance_classes"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy substance_classes: %w", err)
	}
	return n, nil
}

func CopyClinicalDrugs(ctx context.Context, tx pgx.Tx, rows []BulkClinicalDrugRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{
		"clinical_drug_id", "dataset_version_id", "rxcui", "canonical_name",
		"dosage_form", "route", "is_combination", "provenance", "search_document",
	}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{
			r.ClinicalDrugID, r.DatasetVersionID, r.RxCUI, r.CanonicalName,
			r.DosageForm, r.Route, r.IsCombination, defaultJSON(r.Provenance), r.SearchDocument,
		}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"clinical_drugs"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy clinical_drugs: %w", err)
	}
	return n, nil
}

func CopyClinicalDrugIngredients(ctx context.Context, tx pgx.Tx, rows []BulkIngredientRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{
		"clinical_drug_id", "substance_id", "basis_of_strength_substance_id",
		"numerator_value", "numerator_ucum", "denominator_value", "denominator_ucum",
	}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{
			r.ClinicalDrugID, r.SubstanceID, r.BasisOfStrengthSubstanceID,
			r.NumeratorValue, r.NumeratorUCUM, r.DenominatorValue, r.DenominatorUCUM,
		}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"clinical_drug_ingredients"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy clinical_drug_ingredients: %w", err)
	}
	return n, nil
}

func CopyProducts(ctx context.Context, tx pgx.Tx, rows []BulkProductRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{
		"product_id", "dataset_version_id", "clinical_drug_id", "country_code",
		"brand_name", "is_generic", "manufacturer_name", "regulatory_agency",
		"marketing_status", "approval_number", "approval_date",
		"imprint_data", "monograph_sections", "provenance",
	}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{
			r.ProductID, r.DatasetVersionID, r.ClinicalDrugID, r.CountryCode,
			r.BrandName, r.IsGeneric, r.ManufacturerName, r.RegulatoryAgency,
			r.MarketingStatus, r.ApprovalNumber, r.ApprovalDate,
			defaultJSON(r.ImprintData), defaultJSON(r.MonographSections), defaultJSON(r.Provenance),
		}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"products"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy products: %w", err)
	}
	return n, nil
}

func CopyProductPackages(ctx context.Context, tx pgx.Tx, rows []BulkPackageRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{"package_id", "product_id", "code_system", "package_code", "raw_code", "package_description"}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{r.PackageID, r.ProductID, r.CodeSystem, r.PackageCode, r.RawCode, r.PackageDescription}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"product_packages"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy product_packages: %w", err)
	}
	return n, nil
}

func CopyExternalCodes(ctx context.Context, tx pgx.Tx, rows []BulkExternalCodeRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	cols := []string{"dataset_version_id", "code_system", "code_value", "entity_type", "entity_id", "is_primary"}
	src := pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		return []any{r.DatasetVersionID, r.CodeSystem, r.CodeValue, r.EntityType, r.EntityID, r.IsPrimary}, nil
	})
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"external_codes"}, cols, src)
	if err != nil {
		return 0, fmt.Errorf("copy external_codes: %w", err)
	}
	return n, nil
}

// AnalyzeCatalogTables updates PostgreSQL planner statistics after large COPY bulk loads.
func AnalyzeCatalogTables(ctx context.Context, tx pgx.Tx) error {
	for _, stmt := range []string{
		"ANALYZE substances",
		"ANALYZE clinical_drugs",
		"ANALYZE clinical_drug_ingredients",
		"ANALYZE products",
		"ANALYZE product_packages",
		"ANALYZE external_codes",
	} {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	return nil
}

func defaultJSON(b []byte) []byte {
	if len(b) == 0 {
		return []byte("{}")
	}
	return b
}
