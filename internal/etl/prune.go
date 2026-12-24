package etl

import (
	"context"
	"errors"
	"fmt"

	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PruneSummary reports which dataset snapshots were retained and which were deleted.
type PruneSummary struct {
	KeptVersions    []string
	DeletedVersions []string
}

// PruneSnapshots keeps the active dataset version plus up to (keep-1) most recent inactive
// snapshots for rollback, deleting older versions atomically leaf-to-root for fast bulk cleanup.
func PruneSnapshots(ctx context.Context, pool *pgxpool.Pool, keep int) (*PruneSummary, error) {
	if keep < 1 {
		return nil, errors.New("keep must be at least 1")
	}

	q := sqlcgen.New(pool)
	versions, err := q.ListDatasetVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list dataset versions: %w", err)
	}

	summary := &PruneSummary{
		KeptVersions:    []string{},
		DeletedVersions: []string{},
	}

	inactiveBudget := keep - 1
	hasActive := false
	for _, v := range versions {
		if v.IsActive {
			hasActive = true
			summary.KeptVersions = append(summary.KeptVersions, v.VersionID)
		}
	}
	if !hasActive {
		inactiveBudget = keep
	}

	inactiveKept := 0
	for _, v := range versions {
		if v.IsActive {
			continue
		}
		if inactiveKept < inactiveBudget {
			inactiveKept++
			summary.KeptVersions = append(summary.KeptVersions, v.VersionID)
			continue
		}
		if err := deleteSnapshotLeafToRoot(ctx, pool, v.VersionID); err != nil {
			return nil, fmt.Errorf("delete dataset version %s: %w", v.VersionID, err)
		}
		summary.DeletedVersions = append(summary.DeletedVersions, v.VersionID)
	}

	return summary, nil
}

// deleteSnapshotLeafToRoot deletes one inactive dataset version leaf-to-root inside a single
// transaction to avoid O(N^2) unindexed FK cascade probes on 100k+ product snapshots.
func deleteSnapshotLeafToRoot(ctx context.Context, pool *pgxpool.Pool, versionID string) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Guard against ever deleting an active snapshot even under concurrent promotion.
	var isActive bool
	if err := tx.QueryRow(ctx, `SELECT is_active FROM dataset_versions WHERE version_id = $1 FOR UPDATE`, versionID).Scan(&isActive); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if isActive {
		return nil
	}

	stmts := []string{
		`DELETE FROM external_codes WHERE dataset_version_id = $1`,
		`DELETE FROM duplication_rules WHERE dataset_version_id = $1`,
		`DELETE FROM pgx_rules WHERE dataset_version_id = $1`,
		`DELETE FROM allergy_cross_reactivity_rules WHERE dataset_version_id = $1`,
		`DELETE FROM dosing_rules WHERE dataset_version_id = $1`,
		`DELETE FROM interaction_rules WHERE dataset_version_id = $1`,
		`DELETE FROM product_packages WHERE product_id IN (SELECT product_id FROM products WHERE dataset_version_id = $1)`,
		`DELETE FROM products WHERE dataset_version_id = $1`,
		`DELETE FROM clinical_drug_ingredients WHERE clinical_drug_id IN (SELECT clinical_drug_id FROM clinical_drugs WHERE dataset_version_id = $1)`,
		`DELETE FROM clinical_drugs WHERE dataset_version_id = $1`,
		`DELETE FROM substance_classes WHERE substance_id IN (SELECT substance_id FROM substances WHERE dataset_version_id = $1)`,
		`UPDATE substances SET parent_moiety_id = NULL WHERE dataset_version_id = $1 AND parent_moiety_id IS NOT NULL`,
		`DELETE FROM substances WHERE dataset_version_id = $1`,
		`UPDATE pharm_classes SET parent_class_id = NULL WHERE dataset_version_id = $1 AND parent_class_id IS NOT NULL`,
		`DELETE FROM pharm_classes WHERE dataset_version_id = $1`,
		`DELETE FROM dataset_versions WHERE version_id = $1 AND is_active = FALSE`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(ctx, stmt, versionID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
