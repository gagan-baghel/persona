package autonomy

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOwnerRequestPriorityBacklogOrdering(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	type item struct {
		id       string
		ownerReq bool
		override bool
		priority string
		created  time.Time
	}
	base := []item{
		{id: "auto-high", ownerReq: false, priority: "high", created: t0},
		{id: "owner-demoted", ownerReq: true, override: true, priority: "", created: t0.Add(time.Minute)},
		{id: "owner-normal", ownerReq: true, override: false, priority: "", created: t0.Add(2 * time.Minute)},
		{id: "owner-high", ownerReq: true, override: false, priority: "high", created: t0.Add(3 * time.Minute)},
		{id: "auto-normal", ownerReq: false, priority: "", created: t0.Add(30 * time.Second)},
		{id: "auto-low", ownerReq: false, priority: "low", created: t0.Add(10 * time.Second)},
	}

	sortIDs := func(boost bool) []string {
		cp := slices.Clone(base)
		slices.SortFunc(cp, func(a, b item) int {
			return CompareBacklogPriority(boost, a.ownerReq, a.override, a.priority, a.created, a.id,
				b.ownerReq, b.override, b.priority, b.created, b.id)
		})
		ids := make([]string, len(cp))
		for i, it := range cp {
			ids[i] = it.id
		}
		return ids
	}

	// Default off: exact legacy ordering (high -> normal -> low, then oldest created_at).
	wantOff := []string{"auto-high", "owner-high", "auto-normal", "owner-demoted", "owner-normal", "auto-low"}
	if got := sortIDs(false); !slices.Equal(got, wantOff) {
		t.Fatalf("boost=false order = %v, want %v", got, wantOff)
	}

	// Opt-in on: verified non-overridden owner requests rank strictly ahead of non-owner work,
	// while owner-demoted items fall back to their explicit priority tier.
	wantOn := []string{"owner-high", "owner-normal", "auto-high", "auto-normal", "owner-demoted", "auto-low"}
	if got := sortIDs(true); !slices.Equal(got, wantOn) {
		t.Fatalf("boost=true order = %v, want %v", got, wantOn)
	}
}

func TestOwnerRequestQueueAndPlacementComparators(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)
	type qitem struct {
		id       string
		ownerReq bool
		override bool
		priority string
		queuedAt time.Time
		batchIdx int
	}
	items := []qitem{
		{id: "auto-first", ownerReq: false, priority: "high", queuedAt: t0, batchIdx: 0},
		{id: "owner-demoted", ownerReq: true, override: true, priority: "low", queuedAt: t0.Add(time.Second), batchIdx: 1},
		{id: "owner-later", ownerReq: true, override: false, priority: "", queuedAt: t0.Add(2 * time.Second), batchIdx: 2},
	}

	// Admission / workspace queue comparator: FIFO when off, owner-requested first when on.
	cpOff := slices.Clone(items)
	slices.SortFunc(cpOff, func(a, b qitem) int {
		return CompareAdmissionQueueEntry(false, a.ownerReq, a.override, a.priority, a.queuedAt, t0, "plan-a", a.batchIdx, a.id,
			b.ownerReq, b.override, b.priority, b.queuedAt, t0, "plan-a", b.batchIdx, b.id)
	})
	if cpOff[0].id != "auto-first" {
		t.Fatalf("admission boost=false first = %q, want auto-first", cpOff[0].id)
	}

	cpOn := slices.Clone(items)
	slices.SortFunc(cpOn, func(a, b qitem) int {
		return CompareAdmissionQueueEntry(true, a.ownerReq, a.override, a.priority, a.queuedAt, t0, "plan-a", a.batchIdx, a.id,
			b.ownerReq, b.override, b.priority, b.queuedAt, t0, "plan-a", b.batchIdx, b.id)
	})
	if got := []string{cpOn[0].id, cpOn[1].id, cpOn[2].id}; !slices.Equal(got, []string{"owner-later", "auto-first", "owner-demoted"}) {
		t.Fatalf("admission boost=true order = %v", got)
	}

	// Pending placement comparator: owner-requested first when on.
	plOn := slices.Clone(items)
	slices.SortFunc(plOn, func(a, b qitem) int {
		return ComparePlacementEntry(true, a.ownerReq, a.override, a.priority, a.queuedAt, a.batchIdx, "plan-a", a.id,
			b.ownerReq, b.override, b.priority, b.queuedAt, b.batchIdx, "plan-a", b.id)
	})
	if got := []string{plOn[0].id, plOn[1].id, plOn[2].id}; !slices.Equal(got, []string{"owner-later", "auto-first", "owner-demoted"}) {
		t.Fatalf("placement boost=true order = %v", got)
	}
}

func TestFormatSupervisorBacklogHintOwnerRequestedTag(t *testing.T) {
	items := []BacklogItem{
		NewBacklogItem("todo-a", "Owner fix", "").WithOwnerRequested(true),
		NewBacklogItem("todo-b", "Owner urgent", "high").WithOwnerRequested(true),
		NewBacklogItem("todo-c", "Auto high", "high"),
	}
	hint := FormatSupervisorBacklogHint(items, 5, 0, 2, "")
	for _, want := range []string{
		`- [todo-a] [owner-requested] "Owner fix"`,
		`- [todo-b] [owner-requested] [high] "Owner urgent"`,
		`- [todo-c] [high] "Auto high"`,
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("backlog hint missing %q:\n%s", want, hint)
		}
	}
}
