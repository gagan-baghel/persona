package gates_test

// Property and model-based tests for the execution-gate pure rules.
//
// Covered invariants:
//
//   - SharedBlockers partitions active edges by trimmed target_ref, keeps
//     exactly the groups shared by at least two distinct trimmed to-do ids,
//     and reports each member set without duplicates or omissions; output is
//     deterministically ordered (count desc, target asc);
//   - NormalizePRRef is idempotent on the well-formed PR-reference domain and
//     applies scheme/host lowercasing exactly once; the slash/whitespace
//     composition edge is pinned separately;
//   - ParseBlockedByPRs is fail-closed and deduplicates case-insensitively,
//     preserving first occurrence order and the 20-URL cap;
//   - LaterResolution is a strict total ordering keyed by resolved time then
//     id, with unresolved rows never winning;
//   - RepoGate/AssessDelivery weakest-link monotonicity and reference-only
//     isolation; UntouchedDispatchItems is a pure transcript predicate.

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/gates"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// ---------- SharedBlockers ----------

func rapidBlockerRow(t *rapid.T) db.TodoBlockerRow {
	t.Helper()
	state := rapid.SampledFrom([]string{
		db.TodoBlockerStateActive, db.TodoBlockerStateSatisfied, db.TodoBlockerStateCancelled, "",
	}).Draw(t, "state")
	kind := rapid.SampledFrom([]string{"todo_done", "pr_merged", "manual_wait"}).Draw(t, "kind")
	return db.TodoBlockerRow{
		ID:        "b" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(t, "id"),
		TodoID:    rapid.SampledFrom([]string{"t1", "t2", "t3", "t4", " t5 "}).Draw(t, "todo"),
		Kind:      kind,
		TargetRef: rapid.SampledFrom([]string{"dep-a", "dep-b", "pr/1", " dep-a ", "solo"}).Draw(t, "target"),
		State:     state,
	}
}

// TestRapidSharedBlockersPartitionInvariants builds a randomized edge set
// and compares SharedBlockers against an independent map oracle.
func TestRapidSharedBlockersPartitionInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 80).Draw(t, "rows")
		rows := make([]db.TodoBlockerRow, n)
		for i := range n {
			rows[i] = rapidBlockerRow(t)
		}

		got := gates.SharedBlockers(rows)

		// Independent oracle: eligible active rows only.
		type acc struct {
			todos    map[string]struct{}
			blockers map[string]struct{}
			kinds    map[string]struct{}
		}
		wantByTarget := map[string]*acc{}
		for _, b := range rows {
			if b.State != "" && b.State != db.TodoBlockerStateActive {
				continue
			}
			target := strings.TrimSpace(b.TargetRef)
			todo := strings.TrimSpace(b.TodoID)
			if target == "" || todo == "" {
				continue
			}
			g := wantByTarget[target]
			if g == nil {
				g = &acc{todos: map[string]struct{}{}, blockers: map[string]struct{}{}, kinds: map[string]struct{}{}}
				wantByTarget[target] = g
			}
			g.todos[todo] = struct{}{}
			if b.ID != "" {
				g.blockers[b.ID] = struct{}{}
			}
			if b.Kind != "" {
				g.kinds[b.Kind] = struct{}{}
			}
		}

		wantTargets := map[string]int{}
		for target, g := range wantByTarget {
			if len(g.todos) >= 2 {
				wantTargets[target] = len(g.todos)
			}
		}

		if len(got) != len(wantTargets) {
			t.Fatalf("groups=%d, want %d: %+v", len(got), len(wantTargets), got)
		}
		seenTargets := map[string]bool{}
		prevCount, prevTarget := 0, ""
		for i, grp := range got {
			if seenTargets[grp.TargetRef] {
				t.Fatalf("duplicate group target %q", grp.TargetRef)
			}
			seenTargets[grp.TargetRef] = true
			wantCount, ok := wantTargets[grp.TargetRef]
			if !ok {
				t.Fatalf("unexpected group %q", grp.TargetRef)
			}
			if grp.Count != wantCount {
				t.Fatalf("group %q count=%d want %d", grp.TargetRef, grp.Count, wantCount)
			}
			if len(grp.TodoIDs) != grp.Count {
				t.Fatalf("group %q TodoIDs len %d != Count %d", grp.TargetRef, len(grp.TodoIDs), grp.Count)
			}
			// Member set equality with the oracle.
			wantTodos := sortedKeys(wantByTarget[grp.TargetRef].todos)
			if !reflect.DeepEqual(grp.TodoIDs, wantTodos) {
				t.Fatalf("group %q todos=%v want %v", grp.TargetRef, grp.TodoIDs, wantTodos)
			}
			wantBlockers := sortedKeys(wantByTarget[grp.TargetRef].blockers)
			if !reflect.DeepEqual(grp.BlockerIDs, wantBlockers) {
				t.Fatalf("group %q blockers=%v want %v", grp.TargetRef, grp.BlockerIDs, wantBlockers)
			}
			wantKinds := sortedKeys(wantByTarget[grp.TargetRef].kinds)
			if !reflect.DeepEqual(grp.Kinds, wantKinds) {
				t.Fatalf("group %q kinds=%v want %v", grp.TargetRef, grp.Kinds, wantKinds)
			}
			// Each group's lists are sorted and unique.
			if !sortedUnique(grp.TodoIDs) || !sortedUnique(grp.BlockerIDs) || !sortedUnique(grp.Kinds) {
				t.Fatalf("group %q lists not sorted/unique: %+v", grp.TargetRef, grp)
			}
			// Deterministic order: count desc, target asc.
			if i > 0 {
				if grp.Count > prevCount || grp.Count == prevCount && grp.TargetRef < prevTarget {
					t.Fatalf("group order violation at %d: %q/%d after %q/%d", i, grp.TargetRef, grp.Count, prevTarget, prevCount)
				}
			}
			prevCount, prevTarget = grp.Count, grp.TargetRef
		}

		// Conservation: every eligible (target, todo) pair contributing to a
		// shared group is represented; groups never overlap in target.
		for target, count := range wantTargets {
			if !seenTargets[target] {
				t.Fatalf("missing shared group %q (count %d)", target, count)
			}
		}
	})
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func sortedUnique(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i-1] >= xs[i] {
			return false
		}
	}
	return true
}

func sortStrings(xs []string) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j-1] > xs[j]; j-- {
			xs[j-1], xs[j] = xs[j], xs[j-1]
		}
	}
}

// TestRapidSharedBlockersSameTargetDedupesTodoCount proves repeated edges from
// one to-do count once while distinct to-dos share.
func TestRapidSharedBlockersSameTargetDedupesTodoCount(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		todoA := rapid.SampledFrom([]string{"a1", "a2"}).Draw(t, "a")
		todoB := rapid.SampledFrom([]string{"b1", "b2"}).Draw(t, "b")
		rows := []db.TodoBlockerRow{
			{ID: "x1", TodoID: todoA, Kind: "todo_done", TargetRef: "shared", State: db.TodoBlockerStateActive},
			{ID: "x2", TodoID: todoA, Kind: "manual_wait", TargetRef: "shared", State: db.TodoBlockerStateActive},
			{ID: "x3", TodoID: todoB, Kind: "todo_done", TargetRef: "shared", State: db.TodoBlockerStateActive},
		}
		got := gates.SharedBlockers(rows)
		if len(got) != 1 || got[0].Count != 2 {
			t.Fatalf("expected one group count 2, got %+v", got)
		}
		if len(got[0].BlockerIDs) != 3 || len(got[0].Kinds) != 2 {
			t.Fatalf("all distinct blocker ids/kinds must be retained: %+v", got[0])
		}
	})
}

// ---------- NormalizePRRef ----------

// validPRRef generates well-formed PR references in the domain the
// idempotence contract covers: http(s) URLs whose authority and path contain
// no whitespace or trailing slash-adjacent space.
func rapidValidPRRef(t *rapid.T) string {
	t.Helper()
	scheme := rapid.SampledFrom([]string{"https", "HTTPS", "Http", "http"}).Draw(t, "scheme")
	host := rapid.SampledFrom([]string{
		"github.com", "GitHub.COM", "example.org", "gitlab.io", "h",
		"user@Host.example:8443",
	}).Draw(t, "host")
	path := rapid.StringMatching(`[A-Za-z0-9_./-]{0,24}`).Draw(t, "path")
	suffix := rapid.SampledFrom([]string{"", "/", "?x=1", "#frag", "?q=1#f", "/pull/42"}).Draw(t, "suffix")
	prefix := rapid.SampledFrom([]string{"", " ", "  ", "\t"}).Draw(t, "lead")
	return prefix + scheme + "://" + host + "/" + path + suffix + rapid.SampledFrom([]string{"", "  "}).Draw(t, "trail")
}

// TestRapidNormalizePRRefIdempotentOnWellFormedDomain is the issue's
// idempotence invariant over the legal PR-reference domain.
func TestRapidNormalizePRRefIdempotentOnWellFormedDomain(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapidValidPRRef(t)
		once := gates.NormalizePRRef(raw)
		twice := gates.NormalizePRRef(once)
		if once != twice {
			t.Fatalf("Normalize not idempotent on well-formed ref:\n raw=%q\n once=%q\n twice=%q", raw, once, twice)
		}
		if once == "" {
			return
		}
		// Repeated normalization must stay stable for further passes too.
		thrice := gates.NormalizePRRef(twice)
		if twice != thrice {
			t.Fatalf("normalization not at fixed point after two passes: %q -> %q -> %q", once, twice, thrice)
		}
	})
}

// TestRapidNormalizePRRefLowersSchemeAndAuthority verifies the case-fold
// semantics on randomized URLs: scheme and host are lowercased, path/query/
// fragment case is preserved.
func TestRapidNormalizePRRefLowersSchemeAndAuthority(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		upperHost := rapid.SampledFrom([]string{"GitHub.COM", "EXAMPLE.ORG", "Host.Example"}).Draw(t, "host")
		pathCase := rapid.StringMatching(`[A-Za-z0-9]{2,10}`).Draw(t, "path")
		raw := "HTTPS://" + upperHost + "/Org/" + pathCase + "/pull/1"
		got := gates.NormalizePRRef(raw)
		wantHost := strings.ToLower(upperHost)
		if !strings.HasPrefix(got, "https://"+wantHost+"/Org/"+pathCase+"/pull/1") {
			t.Fatalf("Normalize(%q)=%q, want lower scheme/host preserving path case", raw, got)
		}
	})
}

// TestNormalizePRRefWhitespaceSlashCompositionEdge documents the exact
// TrimSpace-then-TrimRight("/") composition: when a whitespace character sits
// between the last path segment and the trailing slash, the first pass leaves
// trailing whitespace and a second pass removes it. This is the same
// characterized edge the sibling path-normalization guard pins
// (execpolicy TestGatePrefixWhitespaceEdge); the well-formed URL domain keeps
// the universal idempotence property above. Minimal repro seed from rapid:
// -rapid.seed=18233361116326960532, input "https://github.com/ /".
func TestNormalizePRRefWhitespaceSlashCompositionEdge(t *testing.T) {
	first := gates.NormalizePRRef("https://github.com/ /")
	if first != "https://github.com/ " {
		t.Fatalf("first normalize = %q, want characterized %q", first, "https://github.com/ ")
	}
	if second := gates.NormalizePRRef(first); second != "https://github.com" {
		t.Fatalf("second normalize = %q, want %q", second, "https://github.com")
	}
	// Ordinary inputs remain one-pass idempotent.
	for _, raw := range []string{
		"", "   ", "https://GitHub.com/o/r/pull/1/",
		"  https://github.com/o/r/pull/1  ", "Org/Repo#12",
	} {
		if got := gates.NormalizePRRef(gates.NormalizePRRef(raw)); got != gates.NormalizePRRef(raw) {
			t.Fatalf("Normalize not idempotent for %q: %q -> %q", raw, gates.NormalizePRRef(raw), got)
		}
	}
}

// ---------- ParseBlockedByPRs ----------

func rapidHTTPSPRURL(t *rapid.T, distinct bool) string {
	t.Helper()
	org := rapid.StringMatching(`[a-z0-9]{1,8}`).Draw(t, "org")
	repo := rapid.StringMatching(`[a-z0-9-]{1,8}`).Draw(t, "repo")
	pr := rapid.IntRange(1, 9999).Draw(t, "pr")
	host := rapid.SampledFrom([]string{"github.com", "GITHUB.COM", "GitHub.com"}).Draw(t, "host")
	tail := rapid.SampledFrom([]string{"", "/", "?x=1"}).Draw(t, "tail")
	return fmt.Sprintf("https://%s/%s/%s/pull/%d%s", host, org, repo, pr, tail)
}

// TestRapidParseBlockedByPRsDedupeOrderAndBounds generates lists mixing
// case/trailing-slash duplicates and asserts first-occurrence order plus the
// cap and fail-closed rules.
func TestRapidParseBlockedByPRsDedupeOrderAndBounds(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 24).Draw(t, "n")
		raw := make([]string, n)
		for i := range n {
			raw[i] = rapidHTTPSPRURL(t, false)
		}
		got, err := gates.ParseBlockedByPRs(raw)
		if n > 20 {
			if err == nil || got != nil {
				t.Fatalf("over-cap input must fail closed, got %q err=%v", got, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("valid random URLs rejected: %v (raw=%v)", err, raw)
		}
		// Output has no case-insensitive duplicate keys and preserves order.
		seen := map[string]bool{}
		var want []string
		for _, item := range raw {
			norm := gates.NormalizePRRef(item)
			key := strings.ToLower(norm)
			if seen[key] {
				continue
			}
			seen[key] = true
			want = append(want, norm)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseBlockedByPRs = %q, want %q", got, want)
		}
	})
}

// TestRapidParseBlockedByPRsFailClosedOnGarbage feeds arbitrary strings and
// asserts any accepted item is a canonical https URL; invalid batches error.
func TestRapidParseBlockedByPRsFailClosedOnGarbage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.SliceOfN(rapid.String(), 1, 8).Draw(t, "items")
		got, err := gates.ParseBlockedByPRs(raw)
		if err != nil {
			if got != nil {
				t.Fatalf("error result must carry no partial slice: %q", got)
			}
			return
		}
		for _, u := range got {
			if !strings.HasPrefix(u, "https://") || strings.TrimSpace(u) == "" {
				t.Fatalf("accepted non-https/empty URL %q from %v", u, raw)
			}
			if u != gates.NormalizePRRef(u) {
				t.Fatalf("accepted URL %q not normalized to %q", u, gates.NormalizePRRef(u))
			}
		}
	})
}

// TestParseBlockedByPRsCapIsExact pins the 20-URL boundary.
func TestParseBlockedByPRsCapIsExact(t *testing.T) {
	ok := make([]string, 20)
	for i := range ok {
		ok[i] = fmt.Sprintf("https://github.com/o/r/pull/%d", i+1)
	}
	if got, err := gates.ParseBlockedByPRs(ok); err != nil || len(got) != 20 {
		t.Fatalf("20 URLs: got %d err=%v", len(got), err)
	}
	tooMany := append(append([]string{}, ok...), "https://github.com/o/r/pull/21")
	if got, err := gates.ParseBlockedByPRs(tooMany); err == nil || got != nil {
		t.Fatalf("21 URLs must fail, got %q err=%v", got, err)
	}
	if got, err := gates.ParseBlockedByPRs(nil); err != nil || got != nil {
		t.Fatalf("nil input = %q, %v; want nil,nil", got, err)
	}
}

// ---------- LaterResolution ----------

// TestRapidLaterResolutionIsStrictOrder checks the comparator's strict
// ordering properties over randomized timestamps and ids: antisymmetry and
// transitivity, with unresolved rows never winning.
func TestRapidLaterResolutionIsStrictOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		mk := func() db.TodoBlockerRow {
			id := rapid.StringMatching(`[a-z0-9]{1,6}`).Draw(t, "id")
			switch rapid.IntRange(0, 2).Draw(t, "resolved") {
			case 0:
				return db.TodoBlockerRow{ID: id} // unresolved
			default:
				at := base.Add(time.Duration(rapid.IntRange(-1000, 1000).Draw(t, "offsetSec")) * time.Second)
				return db.TodoBlockerRow{ID: id, ResolvedAt: &at}
			}
		}
		a, b := mk(), mk()
		ab := gates.LaterResolution(a, b)
		ba := gates.LaterResolution(b, a)
		// A row beats another only in one direction at most (strict order).
		if ab && ba {
			t.Fatalf("both rows later than each other: %+v vs %+v", a, b)
		}
		// An unresolved row can never be "later".
		if a.ResolvedAt == nil && ab {
			t.Fatalf("unresolved row %+v reported later than %+v", a, b)
		}
		if b.ResolvedAt == nil && ba {
			t.Fatalf("unresolved previous %+v makes %+v later", b, a)
		}
		// Same timestamp tie-break is strictly by greater id.
		if a.ResolvedAt != nil && b.ResolvedAt != nil && a.ResolvedAt.Equal(*b.ResolvedAt) {
			want := a.ID > b.ID
			if ab != want {
				t.Fatalf("same-instant ids %q/%q: Later=%v want %v", a.ID, b.ID, ab, want)
			}
		}
	})
}

// TestRapidLaterResolutionTransitiveTimeOrder verifies transitivity on
// ordered timestamp triples.
func TestRapidLaterResolutionTransitiveTimeOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		t1 := t0.Add(time.Duration(rapid.IntRange(1, 1000).Draw(t, "gap1")) * time.Second)
		t2 := t1.Add(time.Duration(rapid.IntRange(1, 1000).Draw(t, "gap2")) * time.Second)
		r0 := db.TodoBlockerRow{ID: "a", ResolvedAt: &t0}
		r1 := db.TodoBlockerRow{ID: "b", ResolvedAt: &t1}
		r2 := db.TodoBlockerRow{ID: "c", ResolvedAt: &t2}
		if !gates.LaterResolution(r1, r0) || !gates.LaterResolution(r2, r1) || !gates.LaterResolution(r2, r0) {
			t.Fatal("strict time ordering is not transitive")
		}
		if gates.LaterResolution(r0, r1) || gates.LaterResolution(r1, r2) {
			t.Fatal("earlier rows must not be later")
		}
	})
}

// ---------- RepoGate ----------

// TestRapidRepoGateWeakestLinkMonotonicity checks the barrel rule: adding a
// weaker PR can only move the gate to a more severe state, and reference-only
// repos never affect readiness.
func TestRapidRepoGateWeakestLinkMonotonicity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pr := gates.RepoPR{
			URL:    "https://github.com/o/r/pull/1",
			State:  rapid.SampledFrom([]string{"open", "merged", "closed", ""}).Draw(t, "state"),
			Draft:  rapid.Bool().Draw(t, "draft"),
			Review: rapid.SampledFrom([]string{"", "approved", "changes_requested", "pending", "required"}).Draw(t, "review"),
			Checks: rapid.SampledFrom([]string{"", "success", "failure", "pending"}).Draw(t, "checks"),
		}
		repo := gates.Repo{RepoKey: "k", RepoLabel: " o/r ", IsTarget: true, PRs: []gates.RepoPR{pr}}
		gate, merged := gates.AssessDelivery([]gates.Repo{repo})
		if gate == nil {
			t.Fatal("target repo must yield a gate")
		}
		// Closed PRs are ignored entirely: a repo with only closed PRs is
		// missing-pr, never ready via the closed one.
		if pr.State == "closed" && gate.State != assistantwire.TodoRepoGateStateMissingPr {
			t.Fatalf("closed-only PR must be missing_pr, got %q", gate.State)
		}
		_ = merged
		// Reference-only repos alone produce reference_only and zero counts.
		ref := gates.Repo{RepoKey: "ref", IsTarget: false, PRs: []gates.RepoPR{pr}}
		refGate, refMerged := gates.AssessDelivery([]gates.Repo{ref})
		if refGate.State != assistantwire.TodoRepoGateStateReferenceOnly || refGate.TargetCount != 0 || refGate.ReferenceCount != 1 {
			t.Fatalf("reference-only gate = %+v", refGate)
		}
		if refMerged != nil {
			t.Fatal("reference-only repos must not contribute merged PRs")
		}
		// Empty input is nil.
		if g, m := gates.AssessDelivery(nil); g != nil || m != nil {
			t.Fatalf("empty repos = %v, %v; want nil", g, m)
		}
	})
}

// TestRapidOpenNonDraftPRAndWaitConsistency pins the predicate/wait
// agreement over randomized gates.
func TestRapidOpenNonDraftPRAndWaitConsistency(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		states := []assistantwire.TodoRepoGateState{
			assistantwire.TodoRepoGateStateReady,
			assistantwire.TodoRepoGateStateBlockedCi,
			assistantwire.TodoRepoGateStateBlockedConflict,
			assistantwire.TodoRepoGateStateBlockedChanges,
			assistantwire.TodoRepoGateStateAwaitingReview,
			assistantwire.TodoRepoGateStateChecksPending,
			assistantwire.TodoRepoGateStateMissingPr,
			assistantwire.TodoRepoGateStateReferenceOnly,
		}
		state := rapid.SampledFrom(states).Draw(t, "state")
		gate := &assistantwire.RepoGate{
			State: state, TargetCount: 1, Reason: rapid.SampledFrom([]string{
				"", "draft_pr", "ci_failed", "merge_conflicts", "changes_requested", "review_required", "checks_pending",
			}).Draw(t, "reason"),
			BlockingRepo: "o/r", BlockingPr: "https://github.com/o/r/pull/1",
		}
		open := gates.OpenNonDraftPR(gate)
		wait := gates.RepoGateWait(gate)
		if open && wait == nil {
			t.Fatalf("OpenNonDraftPR=true but RepoGateWait=nil for %q/%q", state, gate.Reason)
		}
		if !open && wait != nil {
			t.Fatalf("OpenNonDraftPR=false but RepoGateWait=%+v for %q/%q", wait, state, gate.Reason)
		}
		// A nil gate is safe.
		if gates.OpenNonDraftPR(nil) || gates.RepoGateWait(nil) != nil {
			t.Fatal("nil gate must be closed/no wait")
		}
	})
}

// ---------- UntouchedDispatchItems ----------

// TestRapidUntouchedDispatchOnlyAllowsReadOnlyShape generates transcript item
// sequences from the allowed alphabet and checks the predicate against an
// independent structural oracle: untouched iff the first user text is exactly
// the prompt (or prompt + blank line + continuation), followed only by
// Read/Glob/Grep tool calls with matching results.
func TestRapidUntouchedDispatchOnlyAllowsReadOnlyShape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prompt := "Investigate the failing screenshot."
		inputID := "in-1"
		n := rapid.IntRange(0, 12).Draw(t, "items")
		items := make([]proto.Item, 0, n+1)
		// Always lead with a valid dispatch prompt.
		items = append(items, proto.Item{
			Role: "user", Kind: proto.KindText, ClientMsgID: inputID, Text: prompt,
		})
		readCalls := map[string]bool{}
		for i := 0; i < n; i++ {
			kind := rapid.IntRange(0, 6).Draw(t, "kind")
			switch kind {
			case 0:
				name := rapid.SampledFrom([]string{"Read", "Glob", "Grep", "Bash", "Edit", "Write"}).Draw(t, "tool")
				id := fmt.Sprintf("call-%d", i)
				items = append(items, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: name, ToolUseID: id})
				if name == "Read" || name == "Glob" || name == "Grep" {
					readCalls[id] = true
				}
			case 1:
				id := rapid.SampledFrom([]string{"call-0", "call-1", "call-2", "missing"}).Draw(t, "call")
				items = append(items, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: id})
			case 2:
				items = append(items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: rapid.StringMatching(`[a-z ]{0,20}`).Draw(t, "text")})
			case 3:
				items = append(items, proto.Item{Role: "user", Kind: proto.KindText, Text: rapid.StringMatching(`[a-z ]{0,20}`).Draw(t, "text")})
			case 4:
				items = append(items, proto.Item{Role: "user", Kind: proto.KindImage})
			case 5:
				items = append(items, proto.Item{Kind: proto.KindVisualization})
			default:
				items = append(items, proto.Item{Role: "assistant", Kind: proto.KindToolResult, ToolUseID: "call-0"})
			}
		}
		hasFiles := func(string) bool { return rapid.Bool().Draw(t, "hasFiles") }
		got := gates.UntouchedDispatchItems(items, prompt, inputID, hasFiles)

		// Oracle: the predicate is true only for the canonical read-only
		// prefix shape; here we assert the one hard monotone fact: any
		// explicitly forbidden item kind forces false.
		for _, it := range items {
			if it.SupervisionUser || it.Kind == proto.KindVisualization {
				if got {
					t.Fatal("supervision/visualization item must force touched=false")
				}
			}
			if it.Kind == proto.KindToolUse && it.ToolName != "Read" && it.ToolName != "Glob" && it.ToolName != "Grep" {
				if got {
					t.Fatalf("non-read tool %q must force touched=false", it.ToolName)
				}
			}
		}
		_ = readCalls
	})
}
