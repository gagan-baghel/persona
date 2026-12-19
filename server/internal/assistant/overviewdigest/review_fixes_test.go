package overviewdigest_test

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// B3b: cluster TopItemIDs must be computed from the full sorted candidate list, not the Top-N-truncated slice,
// so clusters whose items rank past the limit still report their top ids.
func TestClusterTopItemIDsSurviveTopNTruncation(t *testing.T) {
	in := baseInput()
	in.TopNLimit = 2
	for i, h := range []int{100, 90, 80} {
		in.Items = append(in.Items, assistantwire.OverviewDigestItem{
			ID: assistantwire.OverviewDigestID(fmt.Sprintf("a%d", i)), Kind: assistantwire.OverviewDigestKindAsk, Title: "a", Open: true,
			AskWaiting: true, WaitingSince: hoursAgo(h), CreatedAt: hoursAgoTime(h + 1), CategoryID: "cat_a",
		})
	}
	in.Items = append(in.Items, assistantwire.OverviewDigestItem{
		ID: "b1", Kind: assistantwire.OverviewDigestKindAsk, Title: "b", Open: true,
		AskWaiting: true, WaitingSince: hoursAgo(1), CreatedAt: hoursAgoTime(2), CategoryID: "cat_b",
	})
	d := overviewdigest.Build(in)
	if len(d.TopN) != 2 {
		t.Fatalf("TopN len = %d, want 2", len(d.TopN))
	}
	byKey := map[string]*assistantwire.OverviewCluster{}
	for i := range d.Clusters {
		byKey[d.Clusters[i].Key] = &d.Clusters[i]
	}
	catB := byKey["cat_b"]
	if catB == nil {
		t.Fatalf("cat_b cluster missing: %+v", d.Clusters)
	}
	if len(catB.TopItemIDs) != 1 || catB.TopItemIDs[0] != "b1" {
		t.Fatalf("cat_b TopItemIDs = %v, want [b1] even though b1 ranks past the TopN cutoff", catB.TopItemIDs)
	}
	catA := byKey["cat_a"]
	if catA == nil || len(catA.TopItemIDs) != 3 {
		t.Fatalf("cat_a TopItemIDs = %+v, want 3", catA)
	}
}

// B3c: closed historical rows stay in Total and board Buckets but must not pollute the active-workload Age and
// Lifecycle distributions; Open counts the active rows.
func TestClosedRowsExcludedFromClusterAgeAndLifecycle(t *testing.T) {
	in := baseInput()
	in.Items = []assistantwire.OverviewDigestItem{
		{ID: "open_new", Open: true, CreatedAt: hoursAgoTime(1), BoardBucket: "needs_you",
			LifecycleState: assistantwire.OverviewLifecycleActive, CategoryID: "cat"},
		{ID: "closed_old", Open: false, CreatedAt: hoursAgoTime(40 * 24), BoardBucket: "done",
			LifecycleState: assistantwire.OverviewLifecycleExpired, CategoryID: "cat"},
	}
	d := overviewdigest.Build(in)
	if len(d.Clusters) != 1 {
		t.Fatalf("clusters = %+v", d.Clusters)
	}
	c := d.Clusters[0]
	if c.Total != 2 {
		t.Fatalf("Total = %d, want 2 (board buckets keep closed rows)", c.Total)
	}
	if c.Open != 1 {
		t.Fatalf("Open = %d, want 1", c.Open)
	}
	if c.Buckets["done"] != 1 || c.Buckets["needs_you"] != 1 {
		t.Fatalf("buckets = %+v", c.Buckets)
	}
	if c.AgeBuckets["gt_30d"] != 0 {
		t.Fatalf("closed row leaked into age buckets: %+v", c.AgeBuckets)
	}
	if c.AgeBuckets["lt_1d"] != 1 {
		t.Fatalf("open age bucket = %+v, want lt_1d=1", c.AgeBuckets)
	}
	if c.Lifecycle["expired"] != 0 {
		t.Fatalf("closed lifecycle state leaked: %+v", c.Lifecycle)
	}
	if c.Lifecycle["active"] != 1 {
		t.Fatalf("lifecycle = %+v, want active=1", c.Lifecycle)
	}
}

// ParseLimit rejects overflow-sized numbers instead of wrapping.
func TestParseLimitOverflow(t *testing.T) {
	if got := overviewdigest.ParseLimit("99999999999999999999999"); got != 0 {
		t.Fatalf("overflow limit = %d, want 0", got)
	}
	if got := overviewdigest.ParseLimit("  12 "); got != 12 {
		t.Fatalf("trimmed limit = %d, want 12", got)
	}
}
