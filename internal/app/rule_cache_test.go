package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Khatchi/rxguard/internal/domain/cds/ddi"
)

func TestRuleCache_CachesPerVersionAndReloadsOnFlip(t *testing.T) {
	c := newRuleCache()
	var loads atomic.Int32

	loader := func(_ context.Context, ver string) (*compiledRuleset, error) {
		loads.Add(1)
		return &compiledRuleset{
			versionID: ver,
			ddiRules:  []ddi.Rule{{RuleID: "RULE-" + ver}},
		}, nil
	}

	// Concurrent reads for v1 should trigger only a single load.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, err := c.GetOrLoad(context.Background(), "v1", loader)
			if err != nil {
				t.Errorf("GetOrLoad(v1) error: %v", err)
				return
			}
			if snap.versionID != "v1" || len(snap.ddiRules) != 1 || snap.ddiRules[0].RuleID != "RULE-v1" {
				t.Errorf("unexpected v1 snapshot: %+v", snap)
			}
		}()
	}
	wg.Wait()

	if got := loads.Load(); got != 1 {
		t.Fatalf("loader calls for v1 = %d, want 1", got)
	}

	// Version flip to v2 triggers one reload and replaces cached snapshot.
	snap2, err := c.GetOrLoad(context.Background(), "v2", loader)
	if err != nil {
		t.Fatalf("GetOrLoad(v2) error: %v", err)
	}
	if snap2.versionID != "v2" || snap2.ddiRules[0].RuleID != "RULE-v2" {
		t.Fatalf("unexpected v2 snapshot: %+v", snap2)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("loader calls after flip = %d, want 2", got)
	}

	// Explicit invalidate forces reload on next call.
	c.Invalidate()
	if _, err := c.GetOrLoad(context.Background(), "v2", loader); err != nil {
		t.Fatalf("GetOrLoad(v2) after invalidate error: %v", err)
	}
	if got := loads.Load(); got != 3 {
		t.Fatalf("loader calls after invalidate = %d, want 3", got)
	}
}

func TestRuleCache_PropagatesLoaderErrorWithoutCachingNil(t *testing.T) {
	c := newRuleCache()
	wantErr := errors.New("db temporarily unavailable")

	if _, err := c.GetOrLoad(context.Background(), "v1", func(context.Context, string) (*compiledRuleset, error) {
		return nil, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}

	snap, err := c.GetOrLoad(context.Background(), "v1", func(_ context.Context, ver string) (*compiledRuleset, error) {
		return &compiledRuleset{versionID: ver}, nil
	})
	if err != nil || snap.versionID != "v1" {
		t.Fatalf("recovery load failed: snap=%+v err=%v", snap, err)
	}
}

func TestSummarizeCoverage(t *testing.T) {
	meds := []resolvedMed{
		{InputCode: "RXNORM:1", DisplayName: "Metformin 500 MG", Coverage: CoverageFull},
		{InputCode: "RXNORM:2", DisplayName: "Combo Drug", Coverage: CoveragePartial},
		{InputCode: "NDC:12345678901", DisplayName: "Bulk Catalog Drug", Coverage: CoverageCatalogOnly},
	}
	unmapped := []ddi.UnmappedInput{{Field: "medications[3]", System: "NDC", Code: "99999-999-99", Reason: "code_not_found"}}

	unscreened, summary := summarizeCoverage(meds, unmapped)
	if summary.ScreenedCount != 1 || summary.PartialCount != 1 || summary.CatalogOnlyCount != 1 || summary.UnmappedCount != 1 {
		t.Fatalf("unexpected coverage summary: %+v", summary)
	}
	if len(unscreened) != 2 {
		t.Fatalf("unscreened len = %d, want 2 (%+v)", len(unscreened), unscreened)
	}
	if unscreened[0].Coverage != CoveragePartial || unscreened[1].Coverage != CoverageCatalogOnly {
		t.Fatalf("unexpected unscreened entries: %+v", unscreened)
	}
}

func TestAggregateCoverage(t *testing.T) {
	if got := aggregateCoverage([]string{"full", "full"}); got != CoverageFull {
		t.Fatalf("all full = %q, want full", got)
	}
	if got := aggregateCoverage([]string{"catalog_only"}); got != CoverageCatalogOnly {
		t.Fatalf("all catalog_only = %q, want catalog_only", got)
	}
	if got := aggregateCoverage([]string{"full", "catalog_only"}); got != CoveragePartial {
		t.Fatalf("mixed = %q, want partial", got)
	}
	if got := aggregateCoverage(nil); got != CoverageCatalogOnly {
		t.Fatalf("empty = %q, want catalog_only", got)
	}
}
