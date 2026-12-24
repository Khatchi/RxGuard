package app

import (
	"context"
	"sync"

	"github.com/Khatchi/rxguard/internal/domain/cds/allergy"
	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
	"github.com/Khatchi/rxguard/internal/domain/cds/dosing"
	"github.com/Khatchi/rxguard/internal/domain/cds/duplication"
	"github.com/Khatchi/rxguard/internal/domain/cds/pgx"
)

// compiledRuleset holds an immutable snapshot of all parsed CDS rules for one dataset_version_id.
// Because dataset_versions are immutable once published, this snapshot can be safely shared across
// concurrent requests without copying or per-request Postgres full-table scans.
type compiledRuleset struct {
	versionID        string
	ddiRules         []ddi.Rule
	dosingRules      []dosing.Rule
	allergyRules     []allergy.CrossReactivityRule
	pgxRules         []pgx.Rule
	duplicationRules []duplication.Rule
}

type ruleCache struct {
	mu      sync.RWMutex
	current *compiledRuleset
}

func newRuleCache() *ruleCache {
	return &ruleCache{}
}

func (c *ruleCache) GetOrLoad(ctx context.Context, ver string, loader func(context.Context, string) (*compiledRuleset, error)) (*compiledRuleset, error) {
	c.mu.RLock()
	if c.current != nil && c.current.versionID == ver {
		snap := c.current
		c.mu.RUnlock()
		return snap, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()

	// Double-check after acquiring write lock so concurrent misses on a version flip only load once.
	if c.current != nil && c.current.versionID == ver {
		return c.current, nil
	}

	snap, err := loader(ctx, ver)
	if err != nil {
		return nil, err
	}
	c.current = snap
	return snap, nil
}

func (c *ruleCache) Invalidate() {
	c.mu.Lock()
	c.current = nil
	c.mu.Unlock()
}
