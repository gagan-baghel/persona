package northstar

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The north star's own tests: the readout's rules and the briefing's lines, on values alone (no Service, no database).

func TestNorthStarHelpers(t *testing.T) {
	for _, c := range []struct{ code, msg, want string }{
		{"internal", "assistant exited: No conversation found with session ID: x", "conversation_not_found"},
		{"timeout", "", "timeout"},
		{"node_unreachable", "", "machine_offline"},
		{"", "context canceled", "cancelled"},
		{"claude_missing", "", "claude_missing"},
		{"internal", "boom", "internal"},
	} {
		if got := sendReason(c.code, c.msg); got != c.want {
			t.Errorf("sendReason(%q, %q) = %q, want %q", c.code, c.msg, got, c.want)
		}
	}
	for dir, want := range map[string]bool{"/tmp": true, "/tmp/x/y": true, "/private/tmp/a": true, "/var/folders/ab/T/x": true, "/tmpfoo": false, "/home/me/code": false, "": false} {
		if ProbeDir(dir) != want {
			t.Errorf("probeDir(%q) != %v", dir, want)
		}
	}
	if Percent(1) != "100%" || Percent(2.0/3) != "66.7%" || signedPoints(0.25) != "+25 pp" || signedPoints(-0.0001) != "0 pp" || signed(-2) != "-2" {
		t.Fatal("formatting")
	}
}

// Failure reasons are said in the briefing's language; a node's own code without a text is named as it is.
func TestNorthStarFailureReasonsAreLocalized(t *testing.T) {
	b := Brief{todayOK: true, Today: Readout{Availability: Availability{Failures: []FailureReason{{"conversation_not_found", 2}, {"claude_missing", 1}}}}}
	for l, want := range map[i18n.Lang]string{
		"en":        "Failures by reason: conversation not found 2, other (claude_missing) 1",
		i18n.ZhHans: "失败原因：找不到对话 2, 其他（claude_missing） 1",
		"ja":        "失敗の理由：会話が見つかりません 2, その他（claude_missing） 1",
	} {
		lines := b.Lines(l)
		if lines[2] != want {
			t.Errorf("%s: %q, want %q", l, lines[2], want)
		}
	}
}

func nsCovPtr(t time.Time) *time.Time { return &t }

// TestNorthStarNoiseCaliber pins the point-in-time pending-authorization predicate, the repeat aggregation and the
// compact wait-age formatting. These are pure so a caliber mutation fails here directly.
func TestNorthStarNoiseCaliber(t *testing.T) {
	until := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		card db.NorthStarCard
		want bool
	}{
		{"pending with no resolution", db.NorthStarCard{Status: "pending"}, true},
		{"cancelled with no resolution is not pending", db.NorthStarCard{Status: "cancelled"}, false},
		{"dismissed with no resolution is not pending", db.NorthStarCard{Status: "dismissed"}, false},
		{"expired with no resolution is not pending", db.NorthStarCard{Status: "expired"}, false},
		{"resolved before the window end", db.NorthStarCard{Status: "resolved", ResolvedAt: nsCovPtr(until.Add(-time.Minute))}, false},
		{"resolved exactly at the window end", db.NorthStarCard{Status: "resolved", ResolvedAt: nsCovPtr(until)}, false},
		{"resolved after the window end", db.NorthStarCard{Status: "resolved", ResolvedAt: nsCovPtr(until.Add(time.Minute))}, true},
	} {
		t.Run("auth_pending/"+tc.name, func(t *testing.T) {
			if got := authPendingAt(tc.card, until); got != tc.want {
				t.Fatalf("authPendingAt(%+v) = %v, want %v", tc.card, got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name                   string
		counts                 []int
		wantSources, wantItems int
	}{
		{"no sources", nil, 0, 0},
		{"count one is not a repeat", []int{1}, 0, 0},
		{"one doubled", []int{2}, 1, 1},
		{"one tripled", []int{3}, 1, 2},
		{"single and two repeats", []int{1, 2, 3}, 2, 3},
	} {
		t.Run("repeat/"+tc.name, func(t *testing.T) {
			sources := make([]InterruptSource, 0, len(tc.counts))
			for _, n := range tc.counts {
				sources = append(sources, InterruptSource{Count: n})
			}
			gotSources, gotItems := repeatTally(sources)
			if gotSources != tc.wantSources || gotItems != tc.wantItems {
				t.Fatalf("repeatTally(counts=%v) = (%d,%d), want (%d,%d)", tc.counts, gotSources, gotItems, tc.wantSources, tc.wantItems)
			}
		})
	}

	for d, want := range map[time.Duration]string{
		0: "0m", 40 * time.Minute: "40m", 59 * time.Minute: "59m", 60 * time.Minute: "1h",
		90 * time.Minute: "1h", 3 * time.Hour: "3h", 47 * time.Hour: "47h",
		48 * time.Hour: "2d", 49 * time.Hour: "2d", 72 * time.Hour: "3d",
	} {
		if got := waitAge(d); got != want {
			t.Errorf("waitAge(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestNorthStarInterruptionsRepeatAndPending wires the two noise lenses through the real card aggregation.
func TestNorthStarInterruptionsRepeatAndPending(t *testing.T) {
	t0 := time.Date(2026, 11, 11, 13, 0, 0, 0, time.UTC)
	until := t0.Add(2 * time.Hour)
	cards := []db.NorthStarCard{
		{ID: "a1", Kind: proto.IxPermission, MachineID: "m", SessionID: "worker", UserNotifiedAt: nsCovPtr(t0.Add(10 * time.Minute)), Status: "pending"},
		{ID: "a2", Kind: proto.IxPermission, MachineID: "m", SessionID: "worker", UserNotifiedAt: nsCovPtr(t0.Add(20 * time.Minute)),
			Status: "resolved", ResolvedAt: nsCovPtr(until.Add(5 * time.Minute))},
	}
	q := northStarQuery{Since: t0, Until: until}
	in := interruptions(q, convRoles{}, cards, nil, func(time.Time) bool { return true })
	if in.PendingAuthorization.Count != 2 {
		t.Fatalf("pending count = %d, want 2: %+v", in.PendingAuthorization.Count, in.PendingAuthorization)
	}
	// The first card waited from t0+10m to until: 1h50m = 6600s, longer than the second's 1h40m.
	if in.PendingAuthorization.OldestWaitSeconds != 6600 {
		t.Fatalf("oldest wait = %ds, want 6600s", in.PendingAuthorization.OldestWaitSeconds)
	}
	if in.RepeatedSources != 1 || in.RepeatedItems != 1 {
		t.Fatalf("repeat = sources %d items %d, want 1/1 (sources %+v)", in.RepeatedSources, in.RepeatedItems, in.Sources)
	}
}

// TestNorthStarSync24hBoundary pins the strict (asOf-24h, asOf] coverage predicate, including the exact boundary and
// future clock skew.
func TestNorthStarSync24hBoundary(t *testing.T) {
	asOf := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	roles := convRoles{Leaders: []string{"lead"}}
	for _, tc := range []struct {
		name    string
		offset  time.Duration
		covered bool
	}{
		{"two hours ago", -2 * time.Hour, true},
		{"one minute inside 24h", -(24*time.Hour - time.Minute), true},
		{"exactly 24h ago is not covered", -24 * time.Hour, false},
		{"older than 24h", -26 * time.Hour, false},
		{"a future timestamp is not covered", time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dirs := map[string]*direction{"lead": {Progress: &leaderProgress{At: asOf.Add(tc.offset)}}}
			ps := proactiveSyncAt(asOf, roles, dirs, true, nil)
			if len(ps.Rows) != 1 || ps.Rows[0].Covered24h != tc.covered {
				t.Fatalf("covered = %+v, want %v", ps.Rows, tc.covered)
			}
			wantCovered := 0
			if tc.covered {
				wantCovered = 1
			}
			if ps.Covered != wantCovered {
				t.Fatalf("Covered = %d, want %d", ps.Covered, wantCovered)
			}
		})
	}
}

// TestNorthStarProactiveSyncCaliber pins leader-only denominator, ended exclusion, needs-you trimming, the stuck
// window and the unknown-never-zero / no-direction rules.
func TestNorthStarProactiveSyncCaliber(t *testing.T) {
	asOf := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	roles := convRoles{Main: "main-chat", Leaders: []string{"dot", "lead2", "ended"}}
	dirs := map[string]*direction{
		"dot":   {Progress: &leaderProgress{NeedsYou: "approve the release", At: asOf.Add(-2 * time.Hour)}},
		"lead2": {Progress: &leaderProgress{NeedsYou: "stale ask", At: asOf.Add(-26 * time.Hour)}},
		"ended": {EndedAt: nsCovPtr(asOf.Add(-time.Hour)), Progress: &leaderProgress{At: asOf.Add(-time.Minute)}},
		"stray": {Progress: &leaderProgress{At: asOf.Add(-time.Minute)}}, // in the map, not registered
		"blank": {Progress: &leaderProgress{NeedsYou: "   ", At: asOf.Add(-30 * time.Minute)}},
	}
	stuck := map[string]time.Time{"fresh": asOf.Add(-time.Hour), "old": asOf.Add(-48 * time.Hour)}
	ps := proactiveSyncAt(asOf, roles, dirs, true, stuck)
	if ps.Unknown {
		t.Fatal("a found directions setting must not read unknown")
	}
	if ps.Directions != 2 || ps.Covered != 1 || ps.NeedsYou != 1 {
		t.Fatalf("counts = dirs %d covered %d needsYou %d, want 2/1/1: %+v", ps.Directions, ps.Covered, ps.NeedsYou, ps)
	}
	if ps.Rate == nil || *ps.Rate != 0.5 {
		t.Fatalf("rate = %v, want 0.5", ps.Rate)
	}
	if ps.StuckReported24h != 1 {
		t.Fatalf("stuck 24h = %d, want 1", ps.StuckReported24h)
	}
	if len(ps.Rows) != 2 || ps.Rows[0].SessionID != "dot" {
		t.Fatalf("rows must be the two active leaders sorted, got %+v", ps.Rows)
	}
	if !ps.Rows[0].NeedsYou {
		t.Fatal("dot row should flag needs-you")
	}

	// The setting never existed: unknown and a null rate, never a confident zero.
	unknown := proactiveSyncAt(asOf, convRoles{Leaders: []string{"dot"}}, map[string]*direction{}, false, nil)
	if !unknown.Unknown || unknown.Rate != nil {
		t.Fatalf("missing directions setting must be unknown with nil rate: %+v", unknown)
	}
	if unknown.Rows == nil {
		t.Fatal("Rows must be a non-nil slice so JSON encodes []")
	}

	// No registered leaders at all: no denominator and a null rate.
	none := proactiveSyncAt(asOf, convRoles{}, map[string]*direction{}, true, nil)
	if none.Directions != 0 || none.Rate != nil || len(none.Rows) != 0 {
		t.Fatalf("no leaders must yield 0 directions and nil rate: %+v", none)
	}

	// A covered report whose needs_you is blank whitespace does not count.
	blankRoles := convRoles{Leaders: []string{"blank"}}
	blank := proactiveSyncAt(asOf, blankRoles, map[string]*direction{"blank": dirs["blank"]}, true, nil)
	if blank.NeedsYou != 0 {
		t.Fatalf("blank needs_you must not count: %+v", blank)
	}
	if len(blank.Rows) != 1 || blank.Rows[0].NeedsYou {
		t.Fatalf("blank row must be present and not flag needs-you: %+v", blank.Rows)
	}
}

// TestNorthStarBriefSyncAndNoiseLines composes every new line in all three locales and asserts placeholders are filled.
func TestNorthStarBriefSyncAndNoiseLines(t *testing.T) {
	rich := Brief{todayOK: true, Today: Readout{
		Interruptions: Interruptions{
			RepeatedItems: 3, RepeatedSources: 2,
			PendingAuthorization: assistantwire.PendingAuthBacklog{Count: 2, OldestWaitSeconds: 3*3600 + 600},
		},
		ProactiveSync: &assistantwire.ProactiveSync{Directions: 2, Covered: 1, NeedsYou: 1, WindowHours: 24,
			Rows: []assistantwire.DirectionSync{{SessionID: "a"}, {SessionID: "b"}}},
	}}
	const enSync = "Proactive direction updates in the last 24h:"
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		lines := rich.Lines(l)
		joined := strings.Join(lines, "\n")
		if strings.Contains(joined, "{") || strings.Contains(joined, "}") {
			t.Fatalf("%s line has an unreplaced placeholder:\n%s", l, joined)
		}
		if len(lines) != 6 {
			t.Fatalf("%s expected 6 lines (interrupt/repeat/pending/availability/sync/source), got %d:\n%s", l, len(lines), joined)
		}
	}
	en := strings.Join(rich.Lines(i18n.En), "\n")
	for _, want := range []string{enSync, "1 of 2 reported progress", "blockers needing you: 1",
		"Repeated items from the same session or task and kind: 3 extra",
		"Authorization cards still waiting: 2; oldest 3h"} {
		if !strings.Contains(en, want) {
			t.Fatalf("English lines missing %q:\n%s", want, en)
		}
	}
	zh := strings.Join(rich.Lines(i18n.ZhHans), "\n")
	for _, want := range []string{"活跃方向近 24 小时主动同步", "重复项", "仍待审批的授权卡"} {
		if !strings.Contains(zh, want) {
			t.Fatalf("zh-Hans lines missing %q:\n%s", want, zh)
		}
	}

	if got := syncLine(i18n.En, nil); got != "" {
		t.Fatalf("nil sync line must be empty, got %q", got)
	}
	if got := syncLine(i18n.En, &assistantwire.ProactiveSync{Directions: 0}); got != "" {
		t.Fatalf("zero-direction sync line must be empty, got %q", got)
	}
	unknownLine := syncLine(i18n.En, &assistantwire.ProactiveSync{Unknown: true, Directions: 1})
	if !strings.Contains(unknownLine, "unknown (directions not recorded yet)") {
		t.Fatalf("unknown sync line = %q", unknownLine)
	}
}

// TestUrgentCallNorthStar: a matter that rang is one urgent_call interruption; one the gates stopped is excluded by
// why; a test call is a probe.
func TestUrgentCallNorthStar(t *testing.T) {
	now := time.Now()
	q := northStarQuery{Since: now.Add(-time.Hour), Until: now.Add(time.Hour)}
	events := []db.WorkEvent{
		{At: now, MachineID: "mac", SessionID: "conv", Kind: urgentcall.CallEvent, Detail: map[string]any{"why": urgentcall.WhyRule}},
		{At: now, MachineID: "mac", SessionID: "conv", Kind: urgentcall.CallEvent, Detail: map[string]any{"why": urgentcall.WhyTest, "test": true}},
		{At: now, MachineID: "mac", SessionID: "conv", Kind: urgentcall.SkippedEvent, Detail: map[string]any{"reason": urgentcall.SkipCap}},
	}
	in := interruptions(q, convRoles{}, nil, events, func(time.Time) bool { return true })
	if in.Categories[nsUrgentCall].Count != 1 || in.Total != 1 || in.Excluded.CallSkipped[urgentcall.SkipCap] != 1 || in.Excluded.Probe != 1 {
		t.Fatalf("interruptions %+v (excluded %+v)", in, in.Excluded)
	}
}
