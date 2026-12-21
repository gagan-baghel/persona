package convswitch

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"pgregory.net/rapid"
)

// Property tests for the durable switch book's merge/admission engine and the
// usage-limit return state machine. The oracles are independent references
// written from the stated contracts: step-keyed optimistic concurrency,
// order-preserving merges and a single restore per forward batch.

var rapidBaseTime = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func rapidDrawString(t *rapid.T, name string, values ...string) string {
	return rapid.SampledFrom(values).Draw(t, name)
}

func rapidDrawOutcome(t *rapid.T) string {
	return rapidDrawString(t, "outcome", Queued, Switching, Switched, Refused, Ready, "")
}

func rapidDrawPhase(t *rapid.T) string {
	return rapidDrawString(t, "phase", "", "preparing", "prepared", "active", "accepted", "rejected", "in_doubt", "unexpected")
}

func rapidDrawMachine(t *rapid.T) string {
	return rapidDrawString(t, "machine", "server", "worker-a", "worker-b", "")
}

func rapidDrawSID(t *rapid.T) string {
	return rapidDrawString(t, "sid", "s1", "s2", "chat-x", "chat-y", "")
}

// cloneRapidState deep-copies every slice and pointer the merge engine mutates,
// so progressEdit's before snapshot can never alias the after/current copies.
func cloneRapidState(s ConversationSwitchState) ConversationSwitchState {
	out := ConversationSwitchState{}
	if len(s.Batches) > 0 {
		out.Batches = make([]ConversationSwitchBatch, len(s.Batches))
	}
	for i, b := range s.Batches {
		b.Items = slices.Clone(b.Items)
		if b.Fallback != nil {
			f := *b.Fallback
			b.Fallback = &f
		}
		if b.MachineFallback != nil {
			m := *b.MachineFallback
			b.MachineFallback = &m
		}
		if b.AutoFresh != nil {
			a := *b.AutoFresh
			b.AutoFresh = &a
		}
		out.Batches[i] = b
	}
	return out
}

func drawRapidBook(t *rapid.T, minBatches, maxBatches, maxItems int) ConversationSwitchState {
	nb := rapid.IntRange(minBatches, maxBatches).Draw(t, "batches")
	state := ConversationSwitchState{Batches: make([]ConversationSwitchBatch, 0, nb)}
	for i := 0; i < nb; i++ {
		ni := rapid.IntRange(0, maxItems).Draw(t, "items")
		b := ConversationSwitchBatch{ID: fmt.Sprintf("b%d", i), CreatedAt: rapidBaseTime.Add(time.Duration(i) * time.Minute)}
		for j := 0; j < ni; j++ {
			b.Items = append(b.Items, ConversationSwitchItem{
				Machine:        rapidDrawMachine(t),
				ConversationID: rapidDrawSID(t),
				ExpectedEpoch:  int64(rapid.IntRange(1, 4).Draw(t, "epoch")),
				OperationID:    fmt.Sprintf("op-%d-%d", i, j),
				Version:        uint64(rapid.IntRange(0, 3).Draw(t, "version")),
				Outcome:        rapidDrawOutcome(t),
				Phase:          rapidDrawPhase(t),
			})
		}
		state.Batches = append(state.Batches, b)
	}
	return state
}

// mutateRapidStep applies a random concurrent step-field mutation to one item.
func mutateRapidStep(t *rapid.T, item *ConversationSwitchItem) {
	switch rapid.IntRange(0, 4).Draw(t, "mutation") {
	case 0:
		item.Outcome = rapidDrawOutcome(t)
	case 1:
		item.Phase = rapidDrawPhase(t)
	case 2:
		item.Version += uint64(rapid.IntRange(0, 2).Draw(t, "verBump"))
	case 3:
		item.Outcome, item.Phase = rapidDrawOutcome(t), rapidDrawPhase(t)
	case 4:
		item.Version = uint64(rapid.IntRange(0, 4).Draw(t, "verSet"))
	}
}

// TestRapidProgressMergeAppliesOnlyMatchingSteps is the exact differential
// oracle: it captures the pre-merge current and checks every resulting item
// against an independent implementation of the step-fence rule.
func TestRapidProgressMergeAppliesOnlyMatchingSteps(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		before := drawRapidBook(t, 0, 3, 3)
		after := cloneRapidState(before)
		for i := range after.Batches {
			for j := range after.Batches[i].Items {
				if rapid.Bool().Draw(t, "progress") {
					it := &after.Batches[i].Items[j]
					it.Outcome = rapidDrawOutcome(t)
					it.Phase = rapidDrawPhase(t)
					if rapid.Bool().Draw(t, "bump") {
						it.Version++
					}
				}
			}
		}
		progress := progressEdit(before, after)

		pre := cloneRapidState(before)
		for i := range pre.Batches {
			for j := range pre.Batches[i].Items {
				if rapid.Bool().Draw(t, "concurrent") {
					mutateRapidStep(t, &pre.Batches[i].Items[j])
				}
			}
		}
		current := cloneRapidState(pre)
		if _, err := progress.merge(&current); err != nil {
			t.Fatal(err)
		}

		for i, oldBatch := range before.Batches {
			for j, oldItem := range oldBatch.Items {
				key := oldItem.step(oldBatch.ID)
				preStep := pre.Batches[i].Items[j].step(oldBatch.ID)
				updated, hasProgress := progress.items[key]
				got := current.Batches[i].Items[j]
				if preStep == key && hasProgress {
					want := updated
					want.Version++
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("matching progress did not land exactly once at %s[%d]:\n got=%+v\nwant=%+v", oldBatch.ID, j, got, want)
					}
				} else if !reflect.DeepEqual(got, pre.Batches[i].Items[j]) {
					t.Fatalf("concurrent item was overwritten at %s[%d]:\n got=%+v\npre=%+v", oldBatch.ID, j, got, pre.Batches[i].Items[j])
				}
			}
		}

		// Structural invariants: no batch reorder/duplication/loss in the
		// policy-free path, and item identity/order survive.
		if len(current.Batches) != len(before.Batches) {
			t.Fatalf("batch count changed: before=%d after=%d", len(before.Batches), len(current.Batches))
		}
		for i := range before.Batches {
			if current.Batches[i].ID != before.Batches[i].ID {
				t.Fatalf("batch order/identity changed at %d: %q vs %q", i, current.Batches[i].ID, before.Batches[i].ID)
			}
			for j, oldItem := range before.Batches[i].Items {
				got := current.Batches[i].Items[j]
				if got.Machine != oldItem.Machine || got.ConversationID != oldItem.ConversationID ||
					got.OperationID != oldItem.OperationID || got.ExpectedEpoch != oldItem.ExpectedEpoch {
					t.Fatalf("item identity changed at %s[%d]: %+v", before.Batches[i].ID, j, got)
				}
			}
		}

		// Replaying the identical progress must be a no-op: the stale step
		// keys no longer match, so a duplicate/out-of-order signal cannot apply
		// twice or bump versions again.
		beforeSecond := cloneRapidState(current)
		changedSecond, err := progress.merge(&current)
		if err != nil {
			t.Fatalf("second merge error: %v", err)
		}
		if changedSecond {
			t.Fatalf("replayed progress reported changes")
		}
		if !reflect.DeepEqual(current, beforeSecond) {
			t.Fatalf("replayed progress mutated the book:\nbefore=%+v\nafter=%+v", beforeSecond.Batches, current.Batches)
		}
	})
}

// TestRapidMergeEmptyAndMalformedFailClosed ensures empty/odd inputs never
// panic and never invent batches.
func TestRapidMergeEmptyAndMalformedFailClosed(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		for _, state := range []ConversationSwitchState{
			{},
			{Batches: []ConversationSwitchBatch{{ID: "x"}}},
			{Batches: []ConversationSwitchBatch{{ID: "x", Items: []ConversationSwitchItem{{}}}}},
		} {
			before := cloneRapidState(state)
			p := progressEdit(before, cloneRapidState(before))
			cur := cloneRapidState(state)
			changed, err := p.merge(&cur)
			if err != nil {
				t.Fatalf("merge on empty input errored: %v", err)
			}
			if changed {
				t.Fatal("identical before/after must report no change")
			}
			if !reflect.DeepEqual(cur, state) {
				t.Fatalf("empty progress mutated state: %+v", cur)
			}
		}
	})
}

// rapidAdmissionScope is the independent reference for admissionCheck's scope.
func rapidAdmissionScope(state ConversationSwitchState, batch ConversationSwitchBatch) []itemStep {
	refs := map[assistantwire.SessionRef]bool{}
	ops := map[string]bool{}
	for _, item := range batch.Items {
		if item.Outcome != Refused {
			refs[item.operation().ref] = true
			if item.OperationID != "" {
				ops[item.OperationID] = true
			}
		}
	}
	var steps []itemStep
	for _, b := range state.Batches {
		for _, item := range b.Items {
			if b.ID == batch.RestoreOf || refs[item.operation().ref] || ops[item.OperationID] {
				steps = append(steps, item.step(b.ID))
			}
		}
	}
	return steps
}

// TestRapidAdmissionCheckScope is a differential property: the admission
// predicate must equal the independent scope-equality oracle, including the
// hard "batch already exists" rejection.
func TestRapidAdmissionCheckScope(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		state := drawRapidBook(t, 0, 4, 4)
		candidate := ConversationSwitchBatch{ID: fmt.Sprintf("cand-%d", rapid.IntRange(0, 9).Draw(t, "cand"))}
		switch rapid.IntRange(0, 2).Draw(t, "restoreOf") {
		case 1:
			if len(state.Batches) > 0 {
				candidate.RestoreOf = state.Batches[rapid.IntRange(0, len(state.Batches)-1).Draw(t, "ro")].ID
			}
		case 2:
			candidate.RestoreOf = "missing-restore"
		}
		for j := 0; j < rapid.IntRange(0, 4).Draw(t, "candItems"); j++ {
			candidate.Items = append(candidate.Items, ConversationSwitchItem{
				Machine:        rapidDrawMachine(t),
				ConversationID: rapidDrawSID(t),
				OperationID:    fmt.Sprintf("cand-op-%d", j),
				Outcome:        rapidDrawOutcome(t),
			})
		}

		check := admissionCheck(state, candidate)
		expectedScope := rapidAdmissionScope(state, candidate)

		current := cloneRapidState(state)
		if rapid.Bool().Draw(t, "candidateExists") {
			current.Batches = append(current.Batches, candidate)
		}
		for i := range current.Batches {
			if rapid.Bool().Draw(t, "dropBatch") && len(current.Batches) > 1 {
				current.Batches = append(current.Batches[:i], current.Batches[i+1:]...)
				break
			}
			for j := range current.Batches[i].Items {
				if rapid.Bool().Draw(t, "moveStep") {
					mutateRapidStep(t, &current.Batches[i].Items[j])
				}
			}
		}

		got := check(current)
		want := current.batch(candidate.ID) == nil && slices.Equal(expectedScope, rapidAdmissionScope(current, candidate))
		if got != want {
			t.Fatalf("admission=%v want oracle=%v (candidate=%+v)", got, want, candidate)
		}
		if current.batch(candidate.ID) != nil && got {
			t.Fatal("admission must reject when the candidate batch already exists")
		}
	})
}

// TestRapidQueueLimitReturnSingleRestore proves the linked return is appended
// at most once and only while the admission scope is unchanged.
func TestRapidQueueLimitReturnSingleRestore(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := rapidBaseTime.Add(time.Duration(rapid.Int64Range(-1000, 1000).Draw(t, "sec")) * time.Second)
		item := ConversationSwitchItem{
			Machine: "server", ConversationID: "main", ExpectedEpoch: int64(rapid.IntRange(1, 3).Draw(t, "epoch")),
			OperationID: "forward-op", Outcome: Switching, Phase: "active",
			Before: models.ConversationExecution{Machine: "server", Launcher: "agy"},
		}
		fb := &ConversationSwitchFallback{
			ResetsAt:     now.Add(time.Hour),
			RestoreAt:    now.Add(30 * time.Minute),
			FailedTurnAt: now.Add(-time.Minute),
		}
		forward := ConversationSwitchBatch{ID: "forward", CreatedAt: now.Add(-time.Minute), Items: []ConversationSwitchItem{item}, Fallback: fb, FirstTurn: true}
		before := ConversationSwitchState{Batches: []ConversationSwitchBatch{forward}}

		next := cloneRapidState(before)
		fwd := &next.Batches[0]
		fwd.Items[0].Outcome = Switched
		fwd.Items[0].Phase = "accepted"
		next.QueueLimitReturn(fwd, fwd.Items[0], now)

		progress := progressEdit(before, next)
		change, ok := progress.policies["forward"]
		if !ok || change.restore == nil {
			t.Fatalf("expected linked restore policy change, got %+v", progress.policies)
		}
		restoreID := change.restore.ID

		// Commit against an unchanged scope: the restore must land exactly once.
		current := cloneRapidState(before)
		if _, err := progress.merge(&current); err != nil {
			t.Fatal(err)
		}
		if len(current.Batches) != 2 {
			t.Fatalf("expected forward + one restore, got %d batches: %+v", len(current.Batches), current.Batches)
		}
		gotForward := current.batch("forward")
		if gotForward == nil || !gotForward.Fallback.Done || gotForward.Fallback.RestoreBatch != restoreID {
			t.Fatalf("forward policy not committed: %+v", gotForward)
		}
		back := current.batch(restoreID)
		if back == nil || back.RestoreOf != "forward" || len(back.Items) != 1 {
			t.Fatalf("restore batch missing or malformed: %+v", back)
		}
		ri := back.Items[0]
		if ri.Outcome != Queued || ri.OperationID == "" || ri.OperationID == "forward-op" {
			t.Fatalf("restore item must be a fresh queued operation: %+v", ri)
		}
		if ri.Machine != "server" || ri.ConversationID != "main" {
			t.Fatalf("restore lost target identity: %+v", ri)
		}

		// Replaying the same linked progress must not create a second restore.
		if changed, err := progress.merge(&current); err != nil || changed {
			t.Fatalf("replay returned changed=%v err=%v; batches=%d", changed, err, len(current.Batches))
		}
		if len(current.Batches) != 2 {
			t.Fatalf("duplicate restore after replay: %+v", current.Batches)
		}

		// A concurrent in-scope step change must fail closed: no restore append.
		stale := cloneRapidState(before)
		stale.Batches[0].Items[0].Version++
		p2 := progressEdit(before, next)
		if _, err := p2.merge(&stale); err != nil {
			t.Fatal(err)
		}
		if stale.batch(restoreID) != nil {
			t.Fatalf("restore appended despite concurrent scope change: %+v", stale.Batches)
		}
	})
}

// TestRapidFallbackBlockedContract is the decision oracle for
// LimitFallbackBlockedDetail over arbitrary books, machines, sessions and
// timestamps.
func TestRapidFallbackBlockedContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		state := drawRapidBook(t, 0, 5, 2)
		now := rapidBaseTime.Add(time.Duration(rapid.Int64Range(-100000, 100000).Draw(t, "nowSec")) * time.Second)
		failedAt := time.Time{}
		if rapid.Bool().Draw(t, "hasFailedAt") {
			failedAt = now.Add(time.Duration(rapid.Int64Range(-1000, 1000).Draw(t, "failedOffset")) * time.Second)
		}
		for i := range state.Batches {
			state.Batches[i].Fallback = &ConversationSwitchFallback{
				Done:         rapid.Bool().Draw(t, "done"),
				ResetsAt:     now.Add(time.Duration(rapid.Int64Range(-1000, 1000).Draw(t, "resetOffset")) * time.Second),
				FailedTurnAt: failedAt,
				RestoreAt:    now.Add(time.Duration(rapid.Int64Range(-1000, 1000).Draw(t, "restoreOffset")) * time.Second),
			}
			if len(state.Batches[i].Items) == 0 && rapid.Bool().Draw(t, "addItem") {
				state.Batches[i].Items = append(state.Batches[i].Items, ConversationSwitchItem{
					Machine: rapidDrawMachine(t), ConversationID: rapidDrawSID(t), Outcome: rapidDrawOutcome(t),
				})
			}
			if len(state.Batches[i].Items) > 1 && rapid.Bool().Draw(t, "trimToOne") {
				state.Batches[i].Items = state.Batches[i].Items[:1]
			}
		}
		machine := rapidDrawMachine(t)
		sid := rapidDrawSID(t)

		batch, item, why, ok := state.LimitFallbackBlockedDetail(machine, sid, now, failedAt)
		oracleWhy := rapidFallbackBlockedOracle(state, machine, sid, now, failedAt)
		if ok != (oracleWhy != "") {
			t.Fatalf("blocked ok=%v but oracle=%q (why=%q batch=%q item=%+v)", ok, oracleWhy, why, batch.ID, item)
		}
		if ok {
			// The category fixes the stable sentence family; exact wording is
			// covered by the package's other tests.
			wantFragment := map[string]string{
				"in-flight":   "already on a backup launcher",
				"failed-turn": "could not take this failed turn",
				"reset":       "waits for the reset",
			}[oracleWhy]
			if !strings.Contains(why, wantFragment) {
				t.Fatalf("why=%q must belong to category %q (fragment %q)", why, oracleWhy, wantFragment)
			}
		}
		if got := state.LimitFallbackBlocked(machine, sid, now, failedAt); (got != "") != ok {
			t.Fatalf("LimitFallbackBlocked=%q inconsistent with Detail ok=%v", got, ok)
		}
	})
}

// rapidFallbackBlockedOracle mirrors the documented priority order. It returns
// a stable category rather than the production English sentence.
func rapidFallbackBlockedOracle(state ConversationSwitchState, machine, sid string, now, failedAt time.Time) string {
	for _, b := range state.Batches {
		if b.Fallback == nil || len(b.Items) != 1 || b.Items[0].Machine != machine || b.Items[0].ConversationID != sid {
			continue
		}
		item := b.Items[0]
		refused := item.Outcome == Refused
		switch {
		case !b.Fallback.Done && !refused:
			return "in-flight"
		case refused && !failedAt.IsZero() && b.Fallback.FailedTurnAt.Equal(failedAt):
			return "failed-turn"
		case refused && now.Before(b.Fallback.ResetsAt):
			return "reset"
		}
	}
	return ""
}

// TestRapidFallbackBlockedInFlightMinimal pins the smallest counterexample for
// the "already on a backup launcher" fence: an unfinished non-refused fallback
// batch must block a new start.
func TestRapidFallbackBlockedInFlightMinimal(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		outcome := rapidDrawString(t, "outcome", Queued, Switching)
		state := ConversationSwitchState{Batches: []ConversationSwitchBatch{{
			ID:       "fb",
			Fallback: &ConversationSwitchFallback{Done: false},
			Items:    []ConversationSwitchItem{{Machine: "m", ConversationID: "s", Outcome: outcome}},
		}}}
		if got := state.LimitFallbackBlocked("m", "s", rapidBaseTime, time.Time{}); got == "" {
			t.Fatalf("unfinished %s fallback must block a new switch", outcome)
		}
	})
}

// TestRapidFallbackDeadlineAndDueMonotonic checks Deadline's two branches and
// the earliest-due projection against an independent min reference.
func TestRapidFallbackDeadlineAndDueMonotonic(t *testing.T) {
	if LimitFallbackRecheck != 15*time.Minute {
		t.Fatalf("recheck constant changed: %v", LimitFallbackRecheck)
	}
	rapid.Check(t, func(t *rapid.T) {
		created := rapidBaseTime
		fb := ConversationSwitchFallback{
			ResetsAt:     created.Add(time.Duration(rapid.Int64Range(-5000, 5000).Draw(t, "resetSec")) * time.Second),
			FailedTurnAt: time.Time{},
		}
		if rapid.Bool().Draw(t, "failedTurn") {
			fb.FailedTurnAt = created.Add(-time.Duration(rapid.Int64Range(0, 5000).Draw(t, "failedAgo")) * time.Second)
		}
		dl := fb.Deadline(created)
		if !fb.FailedTurnAt.IsZero() {
			if !dl.Equal(created.Add(LimitFallbackRecheck)) {
				t.Fatalf("failed-turn deadline=%v want %v", dl, created.Add(LimitFallbackRecheck))
			}
		} else if !dl.Equal(fb.ResetsAt) {
			t.Fatalf("reset deadline=%v want ResetsAt=%v", dl, fb.ResetsAt)
		}

		state := drawRapidBook(t, 0, 5, 1)
		wantDue := time.Time{}
		for i := range state.Batches {
			f := &ConversationSwitchFallback{
				Done:      rapid.Bool().Draw(t, "done"),
				RestoreAt: created.Add(time.Duration(rapid.Int64Range(-5000, 5000).Draw(t, "restoreSec")) * time.Second),
			}
			state.Batches[i].Fallback = f
			outcome := rapidDrawOutcome(t)
			if len(state.Batches[i].Items) == 0 {
				state.Batches[i].Items = []ConversationSwitchItem{{Outcome: outcome}}
			} else {
				state.Batches[i].Items[0].Outcome = outcome
			}
			b := state.Batches[i]
			if f.Done || len(b.Items) != 1 {
				continue
			}
			at := f.RestoreAt
			if b.Items[0].Outcome == Queued {
				at = f.Deadline(b.CreatedAt)
			}
			if wantDue.IsZero() || at.Before(wantDue) {
				wantDue = at
			}
		}
		if got := limitFallbackDue(state); !got.Equal(wantDue) {
			t.Fatalf("due=%v want oracle %v", got, wantDue)
		}
	})
}
