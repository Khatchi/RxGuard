package etl

import (
	"context"
	"errors"
	"fmt"

	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PruneSummary struct {
	KeptVersions    []string
	DeletedVersions []string
}

// PruneSnapshots keeps the active dataset version plus up to (keep-1) most recent inactive
// snapshots for rollback, deleting older versions cleanly via ON DELETE CASCADE.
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
		if err := q.DeleteDatasetVersion(ctx, v.VersionID); err != nil {
			return nil, fmt.Errorf("delete dataset version %s: %w", v.VersionID, err)
		}
		summary.DeletedVersions = append(summary.DeletedVersions, v.VersionID)
	}

	return summary, nil
}
