package projection

// Property and model-based tests for the flat Core Task read projection.
//
// Covers the deterministic fingerprint/revision cache contract, the count
// conservation across every Core phase, the direction-field redaction copy,
// prerequisite collection/dedup/self-exclusion and cancellation filtering,
// reconciliation idempotence on the edge-state domain CollectTodoDoneEdgeStates
// actually produces, blocker-target merge semantics, and the monotone/boundary
// properties of the stall/progress helpers in stall.go.

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	todoview "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
	"pgregory.net/rapid"
)

// ---------- Fingerprint / RevisionDigest ----------

func rapidTaskSummary(t *rapid.T) assistantwire.TaskSummary {
	t.Helper()
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).
		Add(time.Duration(rapid.IntRange(-100000, 100000).Draw(t, "sec")) * time.Second)
	phases := assistantwire.CoreTaskPhases
	phase := phases[rapid.IntRange(0, len(phases)-1).Draw(t, "phase")]
	return assistantwire.TaskSummary{
		ID:                     assistantwire.TaskID("task_" + rapid.StringMatching(`[0-9a-f]{8}`).Draw(t, "id")),
		Manager:                assistantwire.TaskManagerID(rapid.SampledFrom([]string{"assistant", "worker-a", "worker-b"}).Draw(t, "manager")),
		Title:                  assistantwire.TaskTitle(rapid.StringMatching(`[A-Za-z ]{1,24}`).Draw(t, "title")),
		Phase:                  phase,
		UpdatedAt:              at,
		CreatedAt:              at.Add(-time.Hour),
		Project:                rapid.SampledFrom([]string{"", "proj-x", "proj-y"}).Draw(t, "project"),
		EffectiveDirectionID:   wireids.ConversationID(rapid.SampledFrom([]string{"", "dir-1", "dir-2"}).Draw(t, "dirID")),
		EffectiveDirectionName: rapid.SampledFrom([]string{"", "Design", "Infra"}).Draw(t, "dirName"),
		AskPending:             rapid.Bool().Draw(t, "ask"),
		Quiet:                  rapid.Bool().Draw(t, "quiet"),
		Priority:               assistantwire.CoreTaskPriority(rapid.SampledFrom([]string{"", "high", "normal", "low"}).Draw(t, "priority")),
	}
}

// TestRapidFingerprintDeterministicAndSensitive pins same-input stability and
// the requirement that perturbing a projected key field changes the digest.
func TestRapidFingerprintDeterministicAndSensitive(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := rapidTaskSummary(t)
		f1 := Fingerprint(base)
		f2 := Fingerprint(base)
		if f1 != f2 {
			t.Fatal("Fingerprint is not deterministic for the same summary")
		}

		// Every key projection field perturbation must change the digest.
		perturbations := []struct {
			name  string
			apply func(*assistantwire.TaskSummary)
		}{
			{"id", func(s *assistantwire.TaskSummary) { s.ID += "x" }},
			{"manager", func(s *assistantwire.TaskSummary) { s.Manager += "-x" }},
			{"title", func(s *assistantwire.TaskSummary) { s.Title += "!" }},
			{"phase", func(s *assistantwire.TaskSummary) {
				s.Phase = nextPhase(s.Phase)
			}},
			{"updatedAt", func(s *assistantwire.TaskSummary) { s.UpdatedAt = s.UpdatedAt.Add(time.Minute) }},
			{"createdAt", func(s *assistantwire.TaskSummary) { s.CreatedAt = s.CreatedAt.Add(time.Minute) }},
			{"project", func(s *assistantwire.TaskSummary) { s.Project += "-x" }},
			{"directionID", func(s *assistantwire.TaskSummary) { s.EffectiveDirectionID += "x" }},
			{"directionName", func(s *assistantwire.TaskSummary) { s.EffectiveDirectionName += "!" }},
			{"askPending", func(s *assistantwire.TaskSummary) { s.AskPending = !s.AskPending }},
			{"quiet", func(s *assistantwire.TaskSummary) { s.Quiet = !s.Quiet }},
			{"priority", func(s *assistantwire.TaskSummary) {
				s.Priority = nextPriority(s.Priority)
			}},
		}
		for _, p := range perturbations {
			changed := base
			p.apply(&changed)
			if Fingerprint(changed) == f1 {
				t.Fatalf("perturbation %q did not change Fingerprint", p.name)
			}
		}
	})
}

func nextPhase(p assistantwire.CoreTaskPhase) assistantwire.CoreTaskPhase {
	for i, ph := range assistantwire.CoreTaskPhases {
		if ph == p {
			return assistantwire.CoreTaskPhases[(i+1)%len(assistantwire.CoreTaskPhases)]
		}
	}
	return assistantwire.CoreTaskPhaseWorking
}

func nextPriority(p assistantwire.CoreTaskPriority) assistantwire.CoreTaskPriority {
	switch p {
	case "high":
		return "low"
	case "low":
		return "normal"
	case "normal":
		return ""
	default:
		return "high"
	}
}

// TestRapidFingerprintCountsFollowPhase proves the fingerprint embeds the
// phase count contribution: a phase change that moves filters changes digest
// even if all other fields are identical.
func TestRapidFingerprintCountsFollowPhase(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := rapidTaskSummary(t)
		base.Phase = assistantwire.CoreTaskPhaseIdle
		idle := Fingerprint(base)
		working := base
		working.Phase = assistantwire.CoreTaskPhaseWorking
		if Fingerprint(working) == idle {
			t.Fatal("idle vs working fingerprints must differ (counts differ)")
		}
		done := base
		done.Phase = assistantwire.CoreTaskPhaseDone
		if Fingerprint(done) == idle {
			t.Fatal("idle vs done fingerprints must differ")
		}
	})
}

// TestRapidRevisionDigestContract checks determinism, view-order
// independence (the sort is internal), meta sensitivity and the token shape.
func TestRapidRevisionDigestContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		meta := []byte(rapid.StringMatching(`[ -~]{1,60}`).Draw(t, "meta"))
		viewCount := rapid.IntRange(0, 12).Draw(t, "views")
		views := make([][32]byte, viewCount)
		for i := range views {
			buf := rapid.SliceOfN(rapid.Byte(), 32, 32).Draw(t, "bytes")
			copy(views[i][:], buf)
		}
		d1 := RevisionDigest(meta, views)
		d2 := RevisionDigest(meta, views)
		if d1 != d2 {
			t.Fatal("RevisionDigest not deterministic")
		}
		if !strings.HasPrefix(d1, `W/"tr-task-v1-`) || !strings.HasSuffix(d1, `"`) {
			t.Fatalf("digest token shape wrong: %q", d1)
		}
		reversed := append([][32]byte(nil), views...)
		for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
			reversed[i], reversed[j] = reversed[j], reversed[i]
		}
		if RevisionDigest(meta, reversed) != d1 {
			t.Fatal("view order must not affect RevisionDigest")
		}
		// Meta contributes.
		otherMeta := append([]byte(nil), meta...)
		otherMeta = append(otherMeta, 'x')
		if bytes.Equal(otherMeta, meta) {
			otherMeta = append(otherMeta, 'y')
		}
		if RevisionDigest(otherMeta, views) == d1 {
			t.Fatal("meta perturbation must change the digest")
		}
		// Each view contributes when present.
		if len(views) > 0 && RevisionDigest(meta, nil) == d1 {
			t.Fatal("non-empty views must contribute to the digest")
		}
	})
}

// ---------- WithoutEffectiveDirections ----------

// TestRapidWithoutEffectiveDirectionsOnlyClearsDirectionPair verifies the
// redaction is a two-field projection with everything else preserved.
func TestRapidWithoutEffectiveDirectionsOnlyClearsDirectionPair(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapidTaskSummary(t)
		s.EffectiveDirectionID = "dir-secret"
		s.EffectiveDirectionName = "Secret direction"
		got := WithoutEffectiveDirections(s)
		if got.EffectiveDirectionID != "" || got.EffectiveDirectionName != "" {
			t.Fatalf("directions not cleared: %+v", got)
		}
		s.EffectiveDirectionID = ""
		s.EffectiveDirectionName = ""
		if !reflect.DeepEqual(got, s) {
			t.Fatalf("WithoutEffectiveDirections changed other fields\n got %+v\nwant %+v", got, s)
		}
	})
}

// ---------- Count conservation ----------

// TestRapidCountConservationAcrossPhases runs every Core phase through Count
// and checks the bucket arithmetic: one row contributes exactly one total,
// closed iff done/cancelled, needs_you iff needs_you/pending_review.
func TestRapidCountConservationAcrossPhases(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var counts assistantwire.TaskListCounts
		for _, phase := range assistantwire.CoreTaskPhases {
			Count(&counts, phase)
		}
		if counts.Open+counts.Closed != len(assistantwire.CoreTaskPhases) {
			t.Fatalf("open+closed=%d, want %d", counts.Open+counts.Closed, len(assistantwire.CoreTaskPhases))
		}
		if counts.Closed != 2 {
			t.Fatalf("closed=%d, want 2 (done+cancelled)", counts.Closed)
		}
		if counts.Open != 5 {
			t.Fatalf("open=%d, want 5", counts.Open)
		}
		if counts.NeedsYou != 2 {
			t.Fatalf("needsYou=%d, want 2 (needs_you+pending_review)", counts.NeedsYou)
		}

		// Per-phase bucket predicate table, randomized nothing needed but
		// repeated accumulation order must not change totals.
		for _, phase := range assistantwire.CoreTaskPhases {
			var c assistantwire.TaskListCounts
			Count(&c, phase)
			closed := phase == assistantwire.CoreTaskPhaseDone || phase == assistantwire.CoreTaskPhaseCancelled
			needs := phase == assistantwire.CoreTaskPhaseNeedsYou || phase == assistantwire.CoreTaskPhasePendingReview
			if c.Closed != boolInt(closed) || c.Open != boolInt(!closed) || c.NeedsYou != boolInt(needs) {
				t.Fatalf("phase %s counts=%+v closed=%v needs=%v", phase, c, closed, needs)
			}
		}
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------- CollectPrerequisiteTodoIDs ----------

func rapidPrereqToken(t *rapid.T) string {
	t.Helper()
	kind := rapid.IntRange(0, 6).Draw(t, "kind")
	switch kind {
	case 0:
		return "todo_" + rapid.StringMatching(`[a-z0-9]{2,10}`).Draw(t, "id")
	case 1:
		return " todo_" + rapid.StringMatching(`[a-z0-9]{2,10}`).Draw(t, "id") + " "
	case 2:
		return rapid.SampledFrom([]string{"", "   ", "\t"}).Draw(t, "blank")
	case 3:
		return rapid.SampledFrom([]string{
			"https://github.com/o/r/pull/1", "org/repo#12", "a/b", "todo_x:1",
			"todo bad", "todo\tb", "todo\nc", "todo?x", "todo#f", "todo\\x",
		}).Draw(t, "junk")
	case 4:
		return "self_" + rapid.StringMatching(`[a-z0-9]{4}`).Draw(t, "self")
	default:
		return rapid.StringMatching(`[a-z0-9_]{1,12}`).Draw(t, "plain")
	}
}

// TestRapidCollectPrerequisiteIDsNoSelfDedupeOrder is the central collection
// invariant over randomized lists.
func TestRapidCollectPrerequisiteIDsNoSelfDedupeOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		selfID := "self_" + rapid.StringMatching(`[a-z0-9]{4}`).Draw(t, "self")
		listCount := rapid.IntRange(1, 4).Draw(t, "lists")
		var lists [][]string
		// Track the oracle first-seen order of accepted trimmed tokens.
		var want []wireids.TodoID
		seen := map[string]bool{}
		for l := 0; l < listCount; l++ {
			n := rapid.IntRange(0, 20).Draw(t, "items")
			list := make([]string, n)
			for i := range n {
				tok := rapidPrereqToken(t)
				if tok == "self_" && false {
					// generator handles self via its own drawn suffix below
				}
				if strings.HasPrefix(tok, "self_") && strings.TrimSpace(tok) != selfID {
					// keep other self_ ids as ordinary tokens
				}
				if rapid.Bool().Draw(t, "forceSelf") {
					tok = selfID
				}
				list[i] = tok
				trimmed := strings.TrimSpace(tok)
				if trimmed == "" || trimmed == strings.TrimSpace(selfID) || hasForbiddenPrereqChar(trimmed) {
					continue
				}
				if !seen[trimmed] {
					seen[trimmed] = true
					want = append(want, wireids.TodoID(trimmed))
				}
			}
			lists = append(lists, list)
		}
		got := CollectPrerequisiteTodoIDs(selfID, lists...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Collect = %v, want first-seen %v", got, want)
		}
		for _, id := range got {
			if id == wireids.TodoID(selfID) {
				t.Fatalf("self id %q must never be collected", selfID)
			}
			if hasForbiddenPrereqChar(id.String()) {
				t.Fatalf("invalid ref %q collected", id)
			}
		}
	})
}

func hasForbiddenPrereqChar(s string) bool {
	return strings.ContainsAny(s, " \t\r\n/:\\?#")
}

// TestRapidCollectPrerequisiteIDsSelfTrimming verifies self matching after
// surrounding whitespace is trimmed.
func TestRapidCollectPrerequisiteIDsSelfTrimming(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		self := "todo_self"
		got := CollectPrerequisiteTodoIDs("  "+self+"  ", []string{" todo_self ", "todo_other", self})
		if len(got) != 1 || got[0] != "todo_other" {
			t.Fatalf("whitespace-padded self must be excluded: %v", got)
		}
	})
}

// ---------- FilterUncancelledAfter ----------

func TestRapidFilterUncancelledAfter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ids := []string{"todo_a", "todo_b", "todo_c", "todo_d"}
		after := rapid.SliceOfN(rapid.SampledFrom(ids), 0, 12).Draw(t, "after")
		cancelled := map[wireids.TodoID]bool{}
		for _, id := range ids {
			if rapid.Bool().Draw(t, "cancel") {
				cancelled[wireids.TodoID(id)] = true
			}
		}
		got := FilterUncancelledAfter(after, cancelled)
		want := make([]string, 0, len(after))
		for _, id := range after {
			if !cancelled[wireids.TodoID(strings.TrimSpace(id))] {
				want = append(want, id)
			}
		}
		if !stringSliceEqual(got, want) {
			t.Fatalf("FilterUncancelledAfter = %#v, want %#v", got, want)
		}
	})
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---------- ReconcilePlanTaskPrerequisiteIDs ----------

// reconcileDomain builds the production-shaped input: edge refs and the
// cancelled map are disjoint, exactly as CollectTodoDoneEdgeStates guarantees
// (cancelled ids that also have a live/satisfied state are deleted from the
// cancelled map).
func rapidReconcileDomain(t *rapid.T) (self string, ids []wireids.TodoID, edgeRefs []string, cancelled map[wireids.TodoID]bool) {
	t.Helper()
	self = "todo_self"
	pool := []string{"todo_a", "todo_b", "todo_c", "todo_d", "todo_e"}
	cancelled = map[wireids.TodoID]bool{}
	for _, id := range pool {
		if rapid.Bool().Draw(t, "cancel") {
			cancelled[wireids.TodoID(id)] = true
		}
	}
	// Collected ids may include cancelled ones (they are filtered first).
	for _, id := range pool {
		if rapid.Bool().Draw(t, "inIds") {
			ids = append(ids, wireids.TodoID(id))
		}
	}
	// Edge refs come only from live/satisfied edges, so never cancelled.
	for _, id := range pool {
		if !cancelled[wireids.TodoID(id)] && rapid.Bool().Draw(t, "inEdges") {
			edgeRefs = append(edgeRefs, id)
		}
	}
	// `ids` are the already-collected prerequisite IDs: CollectPlanPrerequisiteIDs
	// runs CollectPrerequisiteTodoIDs with selfID first, so they are self-free
	// by construction. Self can only enter the merge through raw edgeRefs,
	// which the dedicated test below injects directly.
	return
}

// TestRapidReconcileIdempotentNoSelfNoCancelled checks the issue's headline
// reconciliation invariants on the contract domain.
func TestRapidReconcileIdempotentNoSelfNoCancelled(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		self, ids, edgeRefs, cancelled := rapidReconcileDomain(t)
		first := ReconcilePlanTaskPrerequisiteIDs(self, ids, edgeRefs, cancelled)

		for _, id := range first {
			if id == wireids.TodoID(self) {
				t.Fatalf("reconcile introduced self loop: %v", first)
			}
			if cancelled[id] {
				t.Fatalf("reconcile kept cancelled dependency %s in %v", id, first)
			}
		}
		// Unique and first-seen order.
		seen := map[wireids.TodoID]bool{}
		for _, id := range first {
			if seen[id] {
				t.Fatalf("reconcile produced duplicate %s in %v", id, first)
			}
			seen[id] = true
		}
		// Idempotent: re-running with the same edge/cancelled domain is stable.
		second := ReconcilePlanTaskPrerequisiteIDs(self, first, edgeRefs, cancelled)
		if !reflect.DeepEqual(second, first) {
			t.Fatalf("reconcile not idempotent:\n first=%v\nsecond=%v", first, second)
		}
		third := ReconcilePlanTaskPrerequisiteIDs(self, second, edgeRefs, cancelled)
		if !reflect.DeepEqual(third, first) {
			t.Fatalf("third reconcile differs: %v vs %v", third, first)
		}
	})
}

// TestRapidReconcileAlwaysExcludesSelfEvenFromEdgeRefs proves the self-loop
// guard is universal for arbitrary raw edge refs.
func TestRapidReconcileAlwaysExcludesSelfEvenFromEdgeRefs(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		self := "todo_me"
		got := ReconcilePlanTaskPrerequisiteIDs(self,
			[]wireids.TodoID{"todo_a"}, []string{"todo_me", " todo_me ", "todo_b"}, nil)
		for _, id := range got {
			if id == wireids.TodoID(self) {
				t.Fatalf("self id leaked via edge refs: %v", got)
			}
		}
		if !reflect.DeepEqual(got, []wireids.TodoID{"todo_a", "todo_b"}) {
			t.Fatalf("got %v", got)
		}
	})
}

// TestReconcileEmptyEdgeDomainReturnsCollectedIDsCharacterized pins the fast
// path: with no edge refs and no cancelled map the function returns the
// collected ids verbatim. Its sole caller feeds it output of
// CollectPlanPrerequisiteIDs/CollectPrerequisiteTodoIDs, which already removes
// self, so the no-self guarantee belongs to that collection step (property
// tested above); the merge path additionally re-applies self exclusion.
func TestReconcileEmptyEdgeDomainReturnsCollectedIDsCharacterized(t *testing.T) {
	ids := []wireids.TodoID{"todo_a", "todo_b"}
	if got := ReconcilePlanTaskPrerequisiteIDs("todo_self", ids, nil, nil); !reflect.DeepEqual(got, ids) {
		t.Fatalf("empty edge domain must return collected ids unchanged: %v", got)
	}
}

// TestReconcileOverlappingCancelledEdgeRefsCharacterized documents the raw
// function's composition when a caller violates the CollectTodoDoneEdgeStates
// disjointness invariant (an edgeRef that is also cancelled). Production
// callers always receive the disjoint pair, so this is a robustness
// characterization, not a live-path defect: edgeRefs are merged after the
// id-list cancellation filter and are not themselves cancellation-filtered.
func TestReconcileOverlappingCancelledEdgeRefsCharacterized(t *testing.T) {
	cancelled := map[wireids.TodoID]bool{"todo_c": true}
	got := ReconcilePlanTaskPrerequisiteIDs("todo_self",
		[]wireids.TodoID{"todo_a", "todo_c"}, []string{"todo_c", "todo_b"}, cancelled)
	// The id-list copy drops todo_c; the raw edge ref re-adds it.
	if !reflect.DeepEqual(got, []wireids.TodoID{"todo_a", "todo_c", "todo_b"}) {
		t.Fatalf("characterized overlap output = %v", got)
	}
	// Under the contract domain (disjoint refs) cancellation holds.
	ok := ReconcilePlanTaskPrerequisiteIDs("todo_self",
		[]wireids.TodoID{"todo_a", "todo_c"}, []string{"todo_b"}, cancelled)
	if !reflect.DeepEqual(ok, []wireids.TodoID{"todo_a", "todo_b"}) {
		t.Fatalf("contract-domain reconcile = %v, want todo_a todo_b", ok)
	}
}

// ---------- MergeBlockerTargets ----------

// TestRapidMergeBlockerTargetsSemantics checks extra-wins overlay, no base
// mutation and the empty-map identity fast paths.
func TestRapidMergeBlockerTargetsSemantics(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := map[wireids.TodoID]todoview.BlockerTodo{}
		extra := map[wireids.TodoID]todoview.BlockerTodo{}
		keys := []wireids.TodoID{"todo_a", "todo_b", "todo_c"}
		for _, k := range keys {
			if rapid.Bool().Draw(t, "base") {
				base[k] = todoview.BlockerTodo{ID: k, Title: "base-" + string(k)}
			}
			if rapid.Bool().Draw(t, "extra") {
				extra[k] = todoview.BlockerTodo{ID: k, Title: "extra-" + string(k)}
			}
		}
		baseSnapshot := cloneTargets(base)
		merged := MergeBlockerTargets(base, extra)
		for k, bv := range base {
			ev, inExtra := extra[k]
			want := bv
			if inExtra {
				want = ev
			}
			if merged[k] != want {
				t.Fatalf("merge[%s] = %+v, want %+v", k, merged[k], want)
			}
		}
		if !reflect.DeepEqual(base, baseSnapshot) {
			t.Fatal("MergeBlockerTargets mutated base")
		}
		if len(extra) == 0 && len(base) > 0 {
			if got := MergeBlockerTargets(base, extra); !reflect.DeepEqual(got, base) {
				t.Fatal("empty extra must return base contents")
			}
		}
		if len(base) == 0 && len(extra) > 0 {
			if !reflect.DeepEqual(MergeBlockerTargets(base, extra), extra) {
				t.Fatal("empty base with extra must return extra contents")
			}
		}
	})
}

func cloneTargets(in map[wireids.TodoID]todoview.BlockerTodo) map[wireids.TodoID]todoview.BlockerTodo {
	out := make(map[wireids.TodoID]todoview.BlockerTodo, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ---------- ProjectReadiness / BlockedBy consistency ----------

// TestRapidBlockedByMatchesActiveResolvedEdges builds randomized active
// todo_done blockers with resolved target statuses and checks BlockedBy's
// selection/dedup rule against an oracle.
func TestRapidBlockedByMatchesActiveResolvedEdges(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 30).Draw(t, "blockers")
		blockers := make([]assistantwire.TodoActiveBlocker, n)
		var want []assistantwire.CoreTaskPrerequisite
		seen := map[string]bool{}
		for i := range n {
			id := rapid.SampledFrom([]string{"todo_a", "todo_b", "todo_c", "todo_d"}).Draw(t, "target")
			kind := rapid.SampledFrom([]string{
				string(assistantwire.TodoActiveBlockerKindTodoDone),
				string(assistantwire.TodoActiveBlockerKindExternalPr),
			}).Draw(t, "kind")
			state := rapid.SampledFrom([]string{"active", "satisfied", "cancelled", ""}).Draw(t, "state")
			status := rapid.SampledFrom([]string{"", "open", "done", "cancelled"}).Draw(t, "status")
			title := "Title " + id
			b := assistantwire.TodoActiveBlocker{
				ID:           assistantwire.TodoBlockerID("blk-" + id),
				Kind:         assistantwire.TodoActiveBlockerKind(kind),
				TargetRef:    id,
				State:        assistantwire.TodoBlockerState(state),
				TargetTitle:  title,
				TargetStatus: assistantwire.TodoBlockerTargetStatus(status),
			}
			blockers[i] = b
			if kind == string(assistantwire.TodoActiveBlockerKindTodoDone) &&
				state == "active" && status != "" && id != "" && !seen[id] {
				seen[id] = true
				want = append(want, assistantwire.CoreTaskPrerequisite{
					ID: assistantwire.TaskID(id), Title: title,
				})
			}
		}
		got := BlockedBy(blockers)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("BlockedBy = %+v, want %+v", got, want)
		}
	})
}

// TestRapidProjectReadinessAfterAndWaitsConsistency checks the v2 projection
// never emits a wait for a target already present in afterIDs and that
// projectedAfter deduplicates todo_done refs when replaceAfter is set.
func TestRapidProjectReadinessAfterAndWaitsConsistency(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 20).Draw(t, "edges")
		edges := make([]readinessEdge, n)
		targets := map[wireids.TodoID]todoview.BlockerTodo{}
		for i := range n {
			ref := rapid.SampledFrom([]string{"todo_a", "todo_b", "todo_c"}).Draw(t, "ref")
			kind := rapid.SampledFrom([]string{blockerKindTodoDone, blockerKindPRMerged}).Draw(t, "kind")
			state := blockerStateActive
			edges[i] = readinessEdge{id: "e" + string(rune('a'+i%26)), kind: kind, ref: ref, state: state, attempts: rapid.IntRange(0, 5).Draw(t, "attempts")}
			if kind == blockerKindTodoDone {
				targets[wireids.TodoID(ref)] = todoview.BlockerTodo{ID: wireids.TodoID(ref), Title: "T-" + ref, Status: assistantwire.TodoBlockerTargetStatusOpen}
			}
		}
		afterIDs := rapid.SliceOfNDistinct(
			rapid.SampledFrom([]string{"todo_a", "todo_b", "todo_c", "todo_z"}), 0, 4,
			func(s string) string { return s },
		).Draw(t, "after")

		active, waits, projectedAfter := ProjectReadiness(n, func(i int) (string, string, string, string, int) {
			e := edges[i]
			return e.id, e.kind, e.ref, e.state, e.attempts
		}, afterIDs, targets, true, true, func(string) string { return "legacy" })

		// projectedAfter is the unique ordered todo_done ref set.
		seen := map[string]bool{}
		for _, ref := range projectedAfter {
			if seen[ref] {
				t.Fatalf("projectedAfter duplicate %q", ref)
			}
			seen[ref] = true
			if ref == "" {
				t.Fatal("empty ref in projectedAfter")
			}
		}
		// Every active blocker is represented in active list.
		if len(active) != n {
			t.Fatalf("active blockers=%d, edges=%d", len(active), n)
		}
		// Every todo target contributes at most one handoff wait: afterIDs
		// own their PrerequisiteWait and matching blocker edges are skipped.
		handoffCount := map[string]int{}
		for _, w := range waits {
			if w.Kind == assistantwire.TodoWaitKindTodoHandoff && w.HandoffTodoID != "" {
				handoffCount[w.HandoffTodoID.String()]++
			}
		}
		for id, n := range handoffCount {
			if n > 1 {
				t.Fatalf("handoff wait for %s duplicated %d times: %+v", id, n, waits)
			}
		}
	})
}

type readinessEdge struct {
	id, kind, ref, state string
	attempts             int
}

// ---------- stall.go monotone/boundary properties ----------

func rapidTime(t *rapid.T, base time.Time) time.Time {
	t.Helper()
	return base.Add(time.Duration(rapid.IntRange(-5000, 5000).Draw(t, "delta")) * time.Second)
}

// TestRapidLastSessionProgressIsMaxTimestamp proves the result is never older
// than UpdatedAt and always at least every supplied activity/workflow/subagent
// timestamp.
func TestRapidLastSessionProgressIsMaxTimestamp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		updated := rapidTime(t, base)
		s := proto.Session{UpdatedAt: updated}
		var wantMax = updated
		if rapid.Bool().Draw(t, "activity") {
			at := rapidTime(t, base)
			s.ActivityAt = &at
			if at.After(wantMax) {
				wantMax = at
			}
		}
		wfCount := rapid.IntRange(0, 3).Draw(t, "workflows")
		for i := 0; i < wfCount; i++ {
			w := proto.Workflow{}
			w.StartedAt = rapidTime(t, base)
			w.UpdatedAt = rapidTime(t, base)
			if rapid.Bool().Draw(t, "ended") {
				w.EndedAt = rapidTime(t, base)
			}
			for _, at := range []time.Time{w.StartedAt, w.UpdatedAt, w.EndedAt} {
				if at.After(wantMax) {
					wantMax = at
				}
			}
			agentCount := rapid.IntRange(0, 3).Draw(t, "agents")
			for j := 0; j < agentCount; j++ {
				a := proto.WorkflowAgent{
					StartedAt: rapidTime(t, base),
					UpdatedAt: rapidTime(t, base),
				}
				if rapid.Bool().Draw(t, "agentEnded") {
					a.EndedAt = rapidTime(t, base)
				}
				w.Agents = append(w.Agents, a)
				for _, at := range []time.Time{a.StartedAt, a.UpdatedAt, a.EndedAt} {
					if at.After(wantMax) {
						wantMax = at
					}
				}
			}
			s.Workflows = append(s.Workflows, w)
		}
		subCount := rapid.IntRange(0, 3).Draw(t, "subagents")
		for i := 0; i < subCount; i++ {
			running := rapid.Bool().Draw(t, "running")
			a := proto.Subagent{
				StartedAt: rapidTime(t, base),
				UpdatedAt: rapidTime(t, base),
				Running:   running,
			}
			s.Subagents = append(s.Subagents, a)
			// Production advances StartedAt only for running subagents.
			if running && a.StartedAt.After(wantMax) {
				wantMax = a.StartedAt
			}
			if a.UpdatedAt.After(wantMax) {
				wantMax = a.UpdatedAt
			}
		}
		got := LastSessionProgress(s)
		if !got.Equal(wantMax) {
			t.Fatalf("LastSessionProgress=%v, want max %v", got, wantMax)
		}
	})
}

// TestRapidWorkflowRunningStatusTable pins the two-version live status read.
func TestRapidWorkflowRunningStatusTable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.SampledFrom([]proto.WorkflowStatus{
			"", proto.WorkflowRunning, proto.WorkflowCompleted,
			proto.WorkflowFailed, proto.WorkflowKilled, proto.WorkflowStalled,
			"custom-status",
		}).Draw(t, "status")
		running := rapid.Bool().Draw(t, "running")
		w := proto.Workflow{Status: status, Running: running}
		got := WorkflowRunning(w)
		want := (status == "" || status == proto.WorkflowRunning) && running || status == proto.WorkflowRunning
		// Equivalent explicit oracle: a terminal/known non-running status
		// is false; running status is true; empty status delegates to flag.
		if status != "" && status != proto.WorkflowRunning {
			want = false
		} else if status == proto.WorkflowRunning {
			want = true
		} else {
			want = running
		}
		if got != want {
			t.Fatalf("WorkflowRunning(status=%q,running=%v)=%v want %v", status, running, got, want)
		}
	})
}

// TestRapidAliveBackgroundWorkRunningSignals proves any running workflow or
// subagent is alive; otherwise the monitor expiry/default rules decide.
func TestRapidAliveBackgroundWorkRunningSignals(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
		s := proto.Session{}
		if rapid.Bool().Draw(t, "runningWorkflow") {
			s.Workflows = append(s.Workflows, proto.Workflow{Running: true})
			if !AliveBackgroundWork(s, now) {
				t.Fatal("running workflow must count as alive background work")
			}
			return
		}
		if rapid.Bool().Draw(t, "runningSubagent") {
			s.Subagents = append(s.Subagents, proto.Subagent{Running: true})
			if !AliveBackgroundWork(s, now) {
				t.Fatal("running subagent must count as alive background work")
			}
			return
		}
		// A non-running workflow with a terminal status is not alive.
		s.Workflows = append(s.Workflows, proto.Workflow{Status: proto.WorkflowCompleted, Running: false})
		if AliveBackgroundWork(s, now) {
			t.Fatal("completed workflow must not count as alive")
		}
	})
}

// TestRapidMovingWithinWindowMonotonicity checks that enlarging the window
// cannot turn a moving verdict false, and offline sessions never move.
func TestRapidMovingWithinWindowMonotonicity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
		agents := []proto.Session{{
			Status: proto.StatusWorking, State: proto.StateWorking,
			UpdatedAt: now.Add(-time.Duration(rapid.IntRange(0, 200).Draw(t, "age")) * time.Second),
		}}
		progress := []time.Time{now.Add(-time.Duration(rapid.IntRange(0, 200).Draw(t, "pAge")) * time.Second)}
		w1 := time.Duration(rapid.IntRange(1, 60).Draw(t, "w1")) * time.Second
		w2 := w1 + time.Duration(rapid.IntRange(1, 60).Draw(t, "w2"))*time.Second
		small := MovingWithin(agents, progress, now, w1)
		large := MovingWithin(agents, progress, now, w2)
		if small && !large {
			t.Fatalf("MovingWithin not monotone in window: w=%v true but %v false", w1, w2)
		}
		// Offline agents never count even with fresh progress.
		offline := []proto.Session{{Status: proto.StatusOffline, State: proto.StateWorking, UpdatedAt: now}}
		if MovingWithin(offline, []time.Time{now}, now, time.Hour) {
			t.Fatal("offline session must not count as moving")
		}
	})
}
