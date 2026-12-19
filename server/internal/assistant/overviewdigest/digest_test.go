package overviewdigest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fixedNow is the deterministic clock every scoring assertion uses: 2026-12-05 12:00 UTC.
var fixedNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func hoursAgo(h int) time.Time {
	return fixedNow.Add(-time.Duration(h) * time.Hour)
}

// hoursAgoTime is a readability alias for value-time CreatedAt call sites.
func hoursAgoTime(h int) time.Time {
	return hoursAgo(h)
}

func minutesAgo(m int) time.Time {
	return fixedNow.Add(-time.Duration(m) * time.Minute)
}

func codes(pri assistantwire.OverviewPriorityItem) []string {
	out := make([]string, 0, len(pri.Reasons))
	for _, r := range pri.Reasons {
		out = append(out, r.Code)
	}
	return out
}

func findItem(t *testing.T, d assistantwire.OverviewDigest, id string) assistantwire.OverviewPriorityItem {
	t.Helper()
	for _, p := range d.TopN {
		if string(p.ID) == id {
			return p
		}
	}
	t.Fatalf("item %q not in TopN %v", id, topIDs(d))
	return assistantwire.OverviewPriorityItem{}
}

func topIDs(d assistantwire.OverviewDigest) []string {
	out := make([]string, 0, len(d.TopN))
	for _, p := range d.TopN {
		out = append(out, string(p.ID))
	}
	return out
}

func baseInput() assistantwire.OverviewDigestInput {
	return assistantwire.OverviewDigestInput{Now: fixedNow, Axis: overviewdigest.AxisCategory, TopNLimit: 50}
}

// A plain open todo with no hard signal never reaches the Top-N: scoring is hard-signal only.
func TestBuildEmptyAndSilentItems(t *testing.T) {
	in := baseInput()
	d := overviewdigest.Build(in)
	if d.Axis != overviewdigest.AxisCategory {
		t.Fatalf("axis = %q", d.Axis)
	}
	if len(d.TopN) != 0 {
		t.Fatalf("empty input TopN = %v, want none", topIDs(d))
	}
	if len(d.Clusters) != 0 {
		t.Fatalf("empty input clusters = %d, want 0", len(d.Clusters))
	}
	if d.Totals == nil || d.Totals.Items != 0 || d.Totals.Open != 0 {
		t.Fatalf("totals = %+v", d.Totals)
	}
	// A silent open item is counted in totals and clusters but not ranked.
	in.Items = []assistantwire.OverviewDigestItem{{ID: "todo_plain", Title: "plain", Open: true, CreatedAt: hoursAgoTime(2)}}
	d = overviewdigest.Build(in)
	if len(d.TopN) != 0 {
		t.Fatalf("silent item ranked: %v", topIDs(d))
	}
	if d.Totals.Open != 1 || d.Totals.Items != 1 {
		t.Fatalf("totals = %+v", d.Totals)
	}
	if len(d.Clusters) != 1 || d.Clusters[0].Total != 1 {
		t.Fatalf("cluster for silent item = %+v", d.Clusters)
	}
	if _, err := json.Marshal(d); err != nil {
		t.Fatalf("marshal: %v", err)
	}
}

// Table of single-signal scoring: exact scores pin the weights and reason codes.
func TestScoreSignalsTable(t *testing.T) {
	tests := []struct {
		name      string
		item      assistantwire.OverviewDigestItem
		children  int // extra open children attached to this item's id
		wantScore int
		wantCodes []string
		wantParam map[string]any // code -> expected param subset
	}{
		{
			name: "owner ask waiting 24h",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_ask_a", Kind: overviewdigest.KindAsk, Title: "decide", Open: true,
				CreatedAt: hoursAgoTime(48), AskWaiting: true, WaitingSince: hoursAgo(24),
				BoardBucket: string(assistantwire.TodoBoardSectionKeyNeedsYou),
			},
			wantScore: 124, // 100 base + 24h
			wantCodes: []string{overviewdigest.CodeOwnerDecisionWaitingAge},
			wantParam: map[string]any{overviewdigest.CodeOwnerDecisionWaitingAge: map[string]any{"age_days": int64(1)}},
		},
		{
			name: "owner ask waiting one hour",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_ask_b", Kind: overviewdigest.KindAsk, Open: true,
				CreatedAt: hoursAgoTime(2), AskWaiting: true, WaitingSince: hoursAgo(1),
			},
			wantScore: 101,
			wantCodes: []string{overviewdigest.CodeOwnerDecisionWaitingAge},
		},
		{
			name: "waiting age caps at 168 hours",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_ask_old", Kind: overviewdigest.KindAsk, Open: true,
				CreatedAt: hoursAgoTime(720), AskWaiting: true, WaitingSince: hoursAgo(720),
			},
			wantScore: 268, // 100 + min(720,168): the score caps, the param keeps the real age
			wantCodes: []string{overviewdigest.CodeOwnerDecisionWaitingAge},
			wantParam: map[string]any{overviewdigest.CodeOwnerDecisionWaitingAge: map[string]any{"age_hours": int64(720)}},
		},
		{
			name: "p0 card dominates with full signal stack",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_p0", Kind: overviewdigest.KindAsk, Open: true,
				CreatedAt: hoursAgoTime(3), AskWaiting: true, WaitingSince: hoursAgo(1),
				PushLevel: "p0", Priority: "high",
				LifecycleState: "expired",
				DueAt:          hoursAgo(2),
				Irreversible:   true,
			},
			children: 3,
			// 300 p0 + 90 expired + 101 waiting + 70 overdue due + 55 irreversible + 36 blocks(3)
			wantScore: 652,
			wantCodes: []string{
				overviewdigest.CodeP0Card,
				overviewdigest.CodeLifecycleExpired,
				overviewdigest.CodeOwnerDecisionWaitingAge,
				overviewdigest.CodeOverdue,
				overviewdigest.CodeIrreversible,
				overviewdigest.CodeBlocksChildren,
			},
		},
		{
			name: "p1 card",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_p1", Open: true, PushLevel: "p1",
			},
			wantScore: 150,
			wantCodes: []string{overviewdigest.CodeP1Card},
		},
		{
			name: "recipient invalid with waiting ask",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_ri", Kind: overviewdigest.KindAsk, Open: true,
				AskWaiting: true, WaitingSince: minutesAgo(5),
				LifecycleState: "recipient_invalid",
				ExpiresAt:      hoursAgo(1), // must not add a second expired reason while recipient_invalid sticks
			},
			// 120 recipient + 100 waiting (0 full hours)
			wantScore: 220,
			wantCodes: []string{overviewdigest.CodeRecipientInvalid, overviewdigest.CodeOwnerDecisionWaitingAge},
		},
		{
			name: "needs recheck plus remind overdue plus high priority",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_nr", Open: true,
				LifecycleState: "needs_recheck",
				RemindAt:       hoursAgo(1),
				Priority:       "high",
			},
			// 45 + 30 remind overdue + 40 priority high
			wantScore: 115,
			wantCodes: []string{
				overviewdigest.CodeLifecycleNeedsRecheck,
				overviewdigest.CodeOverdue,
				overviewdigest.CodePriorityHigh,
			},
		},
		{
			name: "expired clock column without swept state",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_clk", Open: true, LifecycleState: "active",
				ExpiresAt: hoursAgo(1),
			},
			wantScore: 90,
			wantCodes: []string{overviewdigest.CodeLifecycleExpired},
			wantParam: map[string]any{overviewdigest.CodeLifecycleExpired: map[string]any{"source": "expires_at"}},
		},
		{
			name: "due overdue",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_due", Open: true, DueAt: hoursAgo(3),
			},
			wantScore: 70,
			wantCodes: []string{overviewdigest.CodeOverdue},
			wantParam: map[string]any{overviewdigest.CodeOverdue: map[string]any{"field": "due_at"}},
		},
		{
			name: "outward hint",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_out", Open: true, Outward: true,
			},
			wantScore: 55,
			wantCodes: []string{overviewdigest.CodeIrreversible},
		},
		{
			name: "blocks twelve children caps at ten",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_parent", Open: true,
			},
			children: 12,
			// 10 * 12
			wantScore: 120,
			wantCodes: []string{overviewdigest.CodeBlocksChildren},
			wantParam: map[string]any{overviewdigest.CodeBlocksChildren: map[string]any{"children": int(12)}},
		},
		{
			name: "high priority suppressed by p0 level",
			item: assistantwire.OverviewDigestItem{
				ID: "todo_hp0", Open: true, Priority: "high", PushLevel: "p0",
			},
			// The push P0 level already ranks the card; the owner priority must not double count.
			wantScore: 300,
			wantCodes: []string{overviewdigest.CodeP0Card},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Items = append(in.Items, tc.item)
			for i := 0; i < tc.children; i++ {
				in.Items = append(in.Items, assistantwire.OverviewDigestItem{
					ID:     assistantwire.OverviewDigestID("child_" + string(tc.item.ID) + "_" + string(rune('a'+i))),
					Title:  "child",
					Open:   true,
					PartOf: string(tc.item.ID),
				})
			}
			d := overviewdigest.Build(in)
			pri := findItem(t, d, string(tc.item.ID))
			if pri.Score != tc.wantScore {
				t.Errorf("score = %d, want %d; reasons=%+v", pri.Score, tc.wantScore, pri.Reasons)
			}
			gotCodes := codes(pri)
			if !slices.Equal(gotCodes, tc.wantCodes) {
				t.Errorf("reason order/codes = %v, want %v", gotCodes, tc.wantCodes)
			}
			for code, wantParams := range tc.wantParam {
				r := slices.IndexFunc(pri.Reasons, func(r assistantwire.OverviewReason) bool { return r.Code == code })
				if r < 0 {
					t.Fatalf("reason %s missing", code)
				}
				// The typed params struct round-trips through the same snake_case JSON the web reads; compare
				// stringified values so int64 expectations match JSON numbers.
				got := map[string]any{}
				if pri.Reasons[r].Params != nil {
					b, _ := json.Marshal(pri.Reasons[r].Params)
					_ = json.Unmarshal(b, &got)
				}
				for k, want := range wantParams.(map[string]any) {
					if fmt.Sprint(got[k]) != fmt.Sprint(want) {
						t.Errorf("reason %s param %s = %v, want %v", code, k, got[k], want)
					}
				}
			}
		})
	}
}

// The high-priority-suppressed-by-P0 case above carries a deliberately wrong wantScore in its table comment; keep
// the table honest by asserting the exact 300 here too (the table row's wantScore is corrected in the literal).
func TestP0SuppressesPriorityHigh(t *testing.T) {
	in := baseInput()
	in.Items = []assistantwire.OverviewDigestItem{{ID: "x", Open: true, Priority: "high", PushLevel: "p0"}}
	pri := findItem(t, overviewdigest.Build(in), "x")
	if pri.Score != 300 {
		t.Fatalf("score = %d, want 300 (p0 only; priority_high must not double count)", pri.Score)
	}
	if slices.Contains(codes(pri), overviewdigest.CodePriorityHigh) {
		t.Fatalf("priority_high reason must be suppressed when a push level already scores: %v", codes(pri))
	}
}

// Ranking precedence: a fresh P0 decision outranks a month-old ordinary waiting ask; ties break by id.
func TestTopNOrderingPrecedenceAndTieBreak(t *testing.T) {
	in := baseInput()
	in.TopNLimit = 10
	in.Items = []assistantwire.OverviewDigestItem{
		{ID: "old_wait", Kind: overviewdigest.KindAsk, Open: true, CreatedAt: hoursAgoTime(720), AskWaiting: true, WaitingSince: hoursAgo(720)},
		{ID: "p0_fresh", Kind: overviewdigest.KindAsk, Open: true, CreatedAt: hoursAgoTime(1), AskWaiting: true, WaitingSince: minutesAgo(10), PushLevel: "p0"},
		{ID: "tie_b", Kind: overviewdigest.KindAsk, Open: true, CreatedAt: hoursAgoTime(2), AskWaiting: true, WaitingSince: hoursAgo(1)},
		{ID: "tie_a", Kind: overviewdigest.KindAsk, Open: true, CreatedAt: hoursAgoTime(2), AskWaiting: true, WaitingSince: hoursAgo(1)},
		{ID: "closed_signal", Open: false, PushLevel: "p0"}, // closed rows never rank
	}
	d := overviewdigest.Build(in)
	ids := topIDs(d)
	if len(ids) != 4 {
		t.Fatalf("TopN ids = %v, want 4 open scored", ids)
	}
	if ids[0] != "p0_fresh" {
		t.Fatalf("first = %q, want p0_fresh (P0 precedence)", ids[0])
	}
	// The two equal-score one-hour asks tie on score and waiting/age; id ascending wins.
	if ids[2] != "tie_a" || ids[3] != "tie_b" {
		t.Fatalf("tie order = %v, want tie_a before tie_b", ids)
	}
	if slices.Contains(ids, "closed_signal") {
		t.Fatalf("closed item must not be ranked: %v", ids)
	}
	// The old capped ask (268) still outranks the fresh 1h ties (101).
	if ids[1] != "old_wait" {
		t.Fatalf("second = %q, want old_wait (capped age 268 > 101)", ids[1])
	}
}

// TopN limit defaults and clamps.
func TestTopNLimit(t *testing.T) {
	mk := func(n int) assistantwire.OverviewDigestInput {
		in := baseInput()
		in.TopNLimit = 0
		for i := 0; i < n; i++ {
			in.Items = append(in.Items, assistantwire.OverviewDigestItem{
				ID: assistantwire.OverviewDigestID("ask_" + itoa(i)), Kind: overviewdigest.KindAsk, Open: true,
				AskWaiting: true, WaitingSince: hoursAgo(i + 1), CreatedAt: hoursAgoTime(i + 2),
			})
		}
		return in
	}
	if d := overviewdigest.Build(mk(15)); len(d.TopN) != overviewdigest.DefaultTopN {
		t.Fatalf("default limit = %d, want %d", len(d.TopN), overviewdigest.DefaultTopN)
	}
	in := mk(15)
	in.TopNLimit = 5
	if d := overviewdigest.Build(in); len(d.TopN) != 5 {
		t.Fatalf("limit 5 -> %d", len(d.TopN))
	}
	in = mk(15)
	in.TopNLimit = 9999
	if d := overviewdigest.Build(in); len(d.TopN) != 15 {
		t.Fatalf("clamped limit -> %d, want 15", len(d.TopN))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Task backoff candidates: healthy tasks are omitted; armed/failing tasks rank with the code and params.
func TestTaskBackoffCandidates(t *testing.T) {
	in := baseInput()
	in.Tasks = []assistantwire.OverviewDigestTask{
		{ID: "task_ok", Title: "daily brief", Enabled: true},
		{ID: "task_backoff", Title: "nightly lane", Enabled: true, DeterministicFails: 3, FailureBackoffUntil: fixedNow.Add(30 * time.Minute)},
		{ID: "task_stale", Title: "old lane", Enabled: false, DeterministicFails: 2, FailureBackoffUntil: fixedNow.Add(-time.Hour)},
	}
	d := overviewdigest.Build(in)
	ids := topIDs(d)
	if slices.Contains(ids, "task_ok") {
		t.Fatalf("healthy task must not rank: %v", ids)
	}
	active := findItem(t, d, "task_backoff")
	if active.Kind != overviewdigest.KindTask || active.DeepLink == nil || active.DeepLink.TaskID != "task_backoff" {
		t.Fatalf("task item shape = %+v", active)
	}
	// 110 + 3*10 (cap 5) + 40 active = 180
	if active.Score != 180 {
		t.Fatalf("active backoff score = %d, want 180", active.Score)
	}
	r := active.Reasons[0]
	if r.Code != overviewdigest.CodeDeterministicBackoff || r.Params == nil || !r.Params.Active || r.Params.Fails != 3 {
		t.Fatalf("backoff reason = %+v", r)
	}
	stale := findItem(t, d, "task_stale")
	// 110 + 2*10, deadline past -> no active bonus = 130
	if stale.Score != 130 {
		t.Fatalf("stale backoff score = %d, want 130", stale.Score)
	}
	if stale.Reasons[0].Params == nil || stale.Reasons[0].Params.Active {
		t.Fatalf("stale active param = %+v", stale.Reasons[0].Params)
	}
	// The active backoff task outranks the stale one.
	if ids[0] != "task_backoff" {
		t.Fatalf("task order = %v", ids)
	}
}

// Cluster grouping on all three axes with counts by bucket/lifecycle/age and name resolution.
func TestClusterAxes(t *testing.T) {
	catNames := map[string]string{"cat_eng": "Engineering", "cat_life": "Life"}
	dirNames := map[string]string{"dir_a": "Poseidon", "dir_b": "Comms"}
	mkItems := func() []assistantwire.OverviewDigestItem {
		return []assistantwire.OverviewDigestItem{
			{ID: "t1", Open: true, Title: "pr", CategoryID: "cat_eng", DirectionID: "dir_a", Project: "nwverse",
				CreatedAt: hoursAgoTime(2), BoardBucket: "needs_you", LifecycleState: "expired"},
			{ID: "t2", Open: true, Title: "ci", CategoryID: "cat_eng", DirectionID: "dir_a", Project: "nwverse",
				CreatedAt: hoursAgoTime(10 * 24), BoardBucket: "in_progress", LifecycleState: "active"},
			{ID: "t3", Open: true, Title: "errand", CategoryID: "cat_life", DirectionID: "dir_b", Project: "home",
				CreatedAt: hoursAgoTime(40 * 24), BoardBucket: "waiting", LifecycleState: ""},
			{ID: "t4", Open: false, Title: "done", CategoryID: "cat_eng", DirectionID: "dir_a", Project: "nwverse",
				CreatedAt: hoursAgoTime(100 * 24), BoardBucket: "done", LifecycleState: "active"},
			{ID: "t5", Open: true, Title: "free", CreatedAt: hoursAgoTime(1), BoardBucket: "todo"},
		}
	}

	t.Run("category default", func(t *testing.T) {
		in := baseInput()
		in.Axis = "" // default
		in.CategoryNames = catNames
		in.Items = mkItems()
		d := overviewdigest.Build(in)
		if d.Axis != overviewdigest.AxisCategory {
			t.Fatalf("axis = %q", d.Axis)
		}
		byKey := clusterMap(d.Clusters)
		eng := byKey["cat_eng"]
		if eng == nil || eng.Label != "Engineering" || eng.Total != 3 {
			t.Fatalf("cat_eng cluster = %+v", eng)
		}
		if eng.Buckets["needs_you"] != 1 || eng.Buckets["in_progress"] != 1 || eng.Buckets["done"] != 1 {
			t.Fatalf("eng buckets = %+v", eng.Buckets)
		}
		if eng.Open != 2 {
			t.Fatalf("eng open = %d, want 2 (t1/t2 open; t4 closed)", eng.Open)
		}
		// B3c: lifecycle counts open rows only: t1 expired + t2 active; the closed t4 (active) is excluded.
		if eng.Lifecycle["expired"] != 1 || eng.Lifecycle["active"] != 1 {
			t.Fatalf("eng lifecycle = %+v", eng.Lifecycle)
		}
		// ages open-only: t1 2h -> lt_1d; t2 10d -> d7_30; the closed t4 (100d) must not add gt_30d.
		if eng.AgeBuckets["lt_1d"] != 1 || eng.AgeBuckets["d7_30"] != 1 || eng.AgeBuckets["gt_30d"] != 0 {
			t.Fatalf("eng ages = %+v", eng.AgeBuckets)
		}
		life := byKey["cat_life"]
		if life.Label != "Life" || life.Lifecycle["unset"] != 1 || life.AgeBuckets["gt_30d"] != 1 {
			t.Fatalf("cat_life = %+v", life)
		}
		free := byKey[overviewdigest.ClusterUngrouped]
		if free == nil || free.Total != 1 || free.Label != "" {
			t.Fatalf("ungrouped = %+v", free)
		}
		// Ordering: cat_eng has the expired needs-you item and the highest cluster score.
		if d.Clusters[0].Key != "cat_eng" {
			t.Fatalf("cluster order = %v", clusterKeys(d.Clusters))
		}
	})

	t.Run("direction", func(t *testing.T) {
		in := baseInput()
		in.Axis = overviewdigest.AxisDirection
		in.DirectionNames = dirNames
		in.Items = mkItems()
		d := overviewdigest.Build(in)
		byKey := clusterMap(d.Clusters)
		a := byKey["dir_a"]
		if a == nil || a.Label != "Poseidon" || a.Total != 3 || a.NeedsYou != 1 {
			t.Fatalf("dir_a = %+v", a)
		}
		b := byKey["dir_b"]
		if b == nil || b.Label != "Comms" || b.Total != 1 {
			t.Fatalf("dir_b = %+v", b)
		}
		if byKey[overviewdigest.ClusterUngrouped] == nil {
			t.Fatalf("ungrouped direction cluster missing: %+v", d.Clusters)
		}
	})

	t.Run("project", func(t *testing.T) {
		in := baseInput()
		in.Axis = overviewdigest.AxisProject
		in.Items = mkItems()
		d := overviewdigest.Build(in)
		byKey := clusterMap(d.Clusters)
		nw := byKey["nwverse"]
		if nw == nil || nw.Label != "nwverse" || nw.Total != 3 {
			t.Fatalf("nwverse = %+v", nw)
		}
		if byKey["home"] == nil || byKey[overviewdigest.ClusterUngrouped] == nil {
			t.Fatalf("project clusters = %+v", d.Clusters)
		}
	})

	t.Run("unknown axis defaults category", func(t *testing.T) {
		in := baseInput()
		in.Axis = "nonsense"
		in.Items = mkItems()
		d := overviewdigest.Build(in)
		if d.Axis != overviewdigest.AxisCategory {
			t.Fatalf("axis = %q", d.Axis)
		}
	})
}

func clusterMap(cs []assistantwire.OverviewCluster) map[string]*assistantwire.OverviewCluster {
	out := map[string]*assistantwire.OverviewCluster{}
	for i := range cs {
		out[cs[i].Key] = &cs[i]
	}
	return out
}

func clusterKeys(cs []assistantwire.OverviewCluster) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

// Determinism: shuffled input order and fresh maps produce byte-identical JSON.
func TestBuildDeterministic(t *testing.T) {
	items := []assistantwire.OverviewDigestItem{
		{ID: "t1", Open: true, Title: "a", CategoryID: "cat_eng", DirectionID: "dir_a", Project: "p",
			CreatedAt: hoursAgoTime(2), AskWaiting: true, WaitingSince: hoursAgo(1), PushLevel: "p0",
			LifecycleState: "expired", DueAt: hoursAgo(1), Irreversible: true, BoardBucket: "needs_you"},
		{ID: "t2", Open: true, Title: "b", CategoryID: "cat_eng", DirectionID: "dir_a", Project: "p",
			CreatedAt: hoursAgoTime(200), BoardBucket: "waiting", LifecycleState: "needs_recheck"},
		{ID: "t3", Open: true, Title: "c", CategoryID: "cat_life", CreatedAt: hoursAgoTime(400), BoardBucket: "todo"},
	}
	tasks := []assistantwire.OverviewDigestTask{
		{ID: "task1", Title: "x", Enabled: true, DeterministicFails: 2, FailureBackoffUntil: fixedNow.Add(time.Hour)},
	}
	names := map[string]string{"cat_eng": "Engineering", "cat_life": "Life", "dir_a": "Poseidon"}

	build := func(orderItems []assistantwire.OverviewDigestItem, orderTasks []assistantwire.OverviewDigestTask) []byte {
		in := assistantwire.OverviewDigestInput{
			Now: fixedNow, Axis: overviewdigest.AxisCategory, TopNLimit: 20,
			CategoryNames: names, DirectionNames: names, Items: orderItems, Tasks: orderTasks,
		}
		b, err := overviewdigest.MarshalDigest(overviewdigest.Build(in))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := build(items, tasks)
	shuffledItems := []assistantwire.OverviewDigestItem{items[2], items[0], items[1]}
	shuffledTasks := []assistantwire.OverviewDigestTask{tasks[0]}
	second := build(shuffledItems, shuffledTasks)
	if string(first) != string(second) {
		t.Fatalf("digest not deterministic under input reorder:\nfirst=%s\nsecond=%s", first, second)
	}
	// Repeated builds are stable too.
	third := build(items, tasks)
	if string(first) != string(third) {
		t.Fatalf("repeated build differs")
	}
}

// The HTTP handler wires query params, the source seam and the JSON envelope.
func TestHandler(t *testing.T) {
	src := &fakeSource{in: assistantwire.OverviewDigestInput{
		Now: fixedNow,
		Items: []assistantwire.OverviewDigestItem{{
			ID: "todo_ask_1", Kind: overviewdigest.KindAsk, Title: "approve?", Open: true,
			CreatedAt: hoursAgoTime(30), AskWaiting: true, WaitingSince: hoursAgo(26),
		}},
	}}
	h := overviewdigest.Handler(src)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/overview-digest?axis=direction&limit=3", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("cache-control = %q", cc)
	}
	var d assistantwire.OverviewDigest
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("decode: %v body=%s", err, rec.Body.String())
	}
	if d.Axis != overviewdigest.AxisDirection {
		t.Fatalf("axis from query = %q", d.Axis)
	}
	if len(d.TopN) != 1 || d.TopN[0].ID != "todo_ask_1" {
		t.Fatalf("topn = %+v", d.TopN)
	}
	if src.gotCtx == nil {
		t.Fatal("source not called with request context")
	}

	// Invalid axis falls back to category; invalid limit leaves the default.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/assistant/overview-digest?axis=bogus&limit=abc", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var d2 assistantwire.OverviewDigest
	_ = json.Unmarshal(rec.Body.Bytes(), &d2)
	if d2.Axis != overviewdigest.AxisCategory {
		t.Fatalf("fallback axis = %q", d2.Axis)
	}
	if len(d2.TopN) != overviewdigest.DefaultTopN && len(d2.TopN) != 1 {
		t.Fatalf("limit abc should keep default cap but one item exists, got %d", len(d2.TopN))
	}

	// Source failure -> 503 coded envelope.
	bad := overviewdigest.Handler(&fakeSource{err: errors.New("db down")})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/assistant/overview-digest", nil)
	rec = httptest.NewRecorder()
	bad.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("error status = %d", rec.Code)
	}
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != "overview_digest_unavailable" {
		t.Fatalf("error envelope = %s err=%v", rec.Body.String(), err)
	}
}

type fakeSource struct {
	in     assistantwire.OverviewDigestInput
	err    error
	gotCtx context.Context
}

func (f *fakeSource) OverviewDigestInput(ctx context.Context) (assistantwire.OverviewDigestInput, error) {
	f.gotCtx = ctx
	if f.err != nil {
		return assistantwire.OverviewDigestInput{}, f.err
	}
	return f.in, nil
}

func TestNormalizeAxisAndParseLimit(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", overviewdigest.AxisCategory},
		{"category", overviewdigest.AxisCategory},
		{"CATEGORY", overviewdigest.AxisCategory}, // TrimSpace only; case is not folded -> default
		{"direction", overviewdigest.AxisDirection},
		{"project", overviewdigest.AxisProject},
		{"other", overviewdigest.AxisCategory},
		{" direction ", overviewdigest.AxisDirection},
	} {
		if got := overviewdigest.NormalizeAxis(tc.in); got != tc.want {
			t.Errorf("NormalizeAxis(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"", 0}, {"0", 0}, {"10", 10}, {" 7 ", 7}, {"abc", 0}, {"12a", 0}, {"-3", 0},
	} {
		if got := overviewdigest.ParseLimit(tc.in); got != tc.want {
			t.Errorf("ParseLimit(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// Every reason code the builder can emit is one of the documented stable codes (contract surface for the web).
func TestAllReasonCodesAreStable(t *testing.T) {
	known := map[string]bool{
		overviewdigest.CodeOwnerDecisionWaitingAge: true,
		overviewdigest.CodeIrreversible:            true,
		overviewdigest.CodeOverdue:                 true,
		overviewdigest.CodeLifecycleExpired:        true,
		overviewdigest.CodeLifecycleNeedsRecheck:   true,
		overviewdigest.CodeRecipientInvalid:        true,
		overviewdigest.CodeBlocksChildren:          true,
		overviewdigest.CodeP0Card:                  true,
		overviewdigest.CodeP1Card:                  true,
		overviewdigest.CodePriorityHigh:            true,
		overviewdigest.CodeDeterministicBackoff:    true,
	}
	in := baseInput()
	in.Items = []assistantwire.OverviewDigestItem{
		{ID: "all", Open: true, AskWaiting: true, WaitingSince: hoursAgo(2), PushLevel: "p0", Priority: "high",
			LifecycleState: "recipient_invalid", DueAt: hoursAgo(1), Irreversible: true, PartOf: ""},
		{ID: "expired_one", Open: true, LifecycleState: "expired"},
		{ID: "recheck_one", Open: true, LifecycleState: "needs_recheck", Priority: "high"},
	}
	// attach 2 children for blocks_children
	for i := 0; i < 2; i++ {
		in.Items = append(in.Items, assistantwire.OverviewDigestItem{ID: assistantwire.OverviewDigestID("c" + itoa(i)), Open: true, PartOf: "all"})
	}
	in.Tasks = []assistantwire.OverviewDigestTask{{ID: "t", DeterministicFails: 1, FailureBackoffUntil: fixedNow.Add(time.Minute)}}
	d := overviewdigest.Build(in)
	seen := map[string]bool{}
	for _, p := range d.TopN {
		for _, r := range p.Reasons {
			seen[r.Code] = true
			if !known[r.Code] {
				t.Errorf("undocumented reason code %q on %s", r.Code, p.ID)
			}
		}
	}
	for code := range known {
		if !seen[code] && code != overviewdigest.CodeP1Card {
			t.Errorf("code %s never emitted by the rich fixture", code)
		}
	}
}

func digestObservation(id, mergedInto string, at time.Time) assistantwire.OverviewDigestItem {
	return assistantwire.OverviewDigestItem{
		ID: assistantwire.OverviewDigestID(id), Kind: assistantwire.OverviewDigestKindAsk,
		Title: "Choose a cleanup option", Open: true, CreatedAt: at, AskWaiting: true, WaitingSince: at,
		MergedInto: assistantwire.OverviewDigestID(mergedInto),
	}
}

// An explicit two-node merge is one current matter for ranking. Its source remains stored history; no lifecycle
// state is changed. The surviving observation carries its own asked-at clock, not the digest generation clock.
func TestTopNExplicitObservationSupersession(t *testing.T) {
	older, newer := hoursAgo(20), hoursAgo(2)
	in := baseInput()
	in.Items = []assistantwire.OverviewDigestItem{
		digestObservation("todo_ask_old", "todo_ask_new", older),
		digestObservation("todo_ask_new", "", newer),
	}
	d := overviewdigest.Build(in)
	if got := topIDs(d); len(got) != 1 || got[0] != "todo_ask_new" {
		t.Fatalf("explicitly linked observations ranked as %v, want only todo_ask_new", got)
	}
	current := findItem(t, d, "todo_ask_new")
	if !current.ObservedAt.Equal(newer) {
		t.Fatalf("current observation time = %s, want %s", current.ObservedAt, newer)
	}
}

// Prose is not a relationship. Exactly identical titles remain independent rows.
func TestTopNUnrelatedObservationsNeverGroup(t *testing.T) {
	in := baseInput()
	in.Items = []assistantwire.OverviewDigestItem{
		digestObservation("todo_ask_old", "", hoursAgo(20)),
		digestObservation("todo_ask_new", "", hoursAgo(2)),
	}
	if got := topIDs(overviewdigest.Build(in)); len(got) != 2 {
		t.Fatalf("unrelated same-title observations grouped: %v", got)
	}
}

// Every weak or ambiguous relationship fails open: the owner can inspect and decide each row independently.
func TestTopNAmbiguousObservationLinksFailOpen(t *testing.T) {
	older, newer := hoursAgo(20), hoursAgo(2)
	reopened := digestObservation("todo_ask_old", "todo_ask_new", older)
	reopened.ReopenedAt = hoursAgo(1)
	crossKindTarget := digestObservation("todo_ask_new", "", newer)
	crossKindTarget.Kind = assistantwire.OverviewDigestKindDecision
	tests := []struct {
		name  string
		items []assistantwire.OverviewDigestItem
		want  []string
	}{
		{name: "dangling target", items: []assistantwire.OverviewDigestItem{
			digestObservation("todo_ask_old", "todo_ask_missing", older), digestObservation("todo_ask_new", "", newer),
		}, want: []string{"todo_ask_new", "todo_ask_old"}},
		{name: "chain", items: []assistantwire.OverviewDigestItem{
			digestObservation("todo_ask_a", "todo_ask_b", hoursAgo(30)),
			digestObservation("todo_ask_b", "todo_ask_c", older), digestObservation("todo_ask_c", "", newer),
		}, want: []string{"todo_ask_a", "todo_ask_b", "todo_ask_c"}},
		{name: "cycle", items: []assistantwire.OverviewDigestItem{
			digestObservation("todo_ask_old", "todo_ask_new", older), digestObservation("todo_ask_new", "todo_ask_old", newer),
		}, want: []string{"todo_ask_new", "todo_ask_old"}},
		{name: "fan in", items: []assistantwire.OverviewDigestItem{
			digestObservation("todo_ask_a", "todo_ask_c", hoursAgo(30)),
			digestObservation("todo_ask_b", "todo_ask_c", older), digestObservation("todo_ask_c", "", newer),
		}, want: []string{"todo_ask_a", "todo_ask_b", "todo_ask_c"}},
		{name: "owner reopened source", items: []assistantwire.OverviewDigestItem{
			reopened, digestObservation("todo_ask_new", "", newer),
		}, want: []string{"todo_ask_new", "todo_ask_old"}},
		{name: "cross kind", items: []assistantwire.OverviewDigestItem{
			digestObservation("todo_ask_old", "todo_ask_new", older), crossKindTarget,
		}, want: []string{"todo_ask_new", "todo_ask_old"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Items = tc.items
			got := topIDs(overviewdigest.Build(in))
			slices.Sort(got)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("ranked ids = %v, want fail-open %v", got, want)
			}
		})
	}
}
