package links_test

// Property and state-machine tests for the task-link lifecycle governor.
//
// The core models three states (suggested / confirmed / rejected) plus an
// implicit missing row. These tests replay arbitrary sequences of upserts,
// confirms and rejects with randomized provenance, authority and confidence,
// and compare every decision against an independent reference model of the
// documented rules:
//
//   - a rejected row is a durable tombstone: automatic writes are refused
//     (BlockedByTombstone, !ShouldWrite) and never resurrect it; only explicit
//     owner authority revives it and clears rejected_at;
//   - a confirmed link is never downgraded by an automatic/lower-authority
//     upsert (PreservedConfirmed, !ShouldWrite);
//   - DecideConfirm promotes/revives and clears the rejection marker;
//     DecideReject sets the marker (or keeps it on an already rejected row)
//     and the resulting state never allows automation.
//
// The same file pins the closed-set parse outcomes and the strict confidence
// ordering algebra.

import (
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"pgregory.net/rapid"
)

type rapidSource struct {
	kind links.SourceKind
	name string
}

func allSources() []rapidSource {
	return []rapidSource{
		{links.SourceKindManual(), "manual"},
		{links.SourceKindURL(), "url"},
		{links.SourceKindJudge(), "judge"},
		{links.SourceKindForward(), "forward"},
		{links.SourceKindHandoff(), "handoff"},
		{links.SourceKindPlan(), "plan"},
		{links.SourceKindBinding(), "binding"},
	}
}

func allConfidences() []links.Confidence {
	return []links.Confidence{
		links.ConfidenceNone(), links.ConfidenceLow(),
		links.ConfidenceMedium(), links.ConfidenceHigh(),
	}
}

func rapidSourceKind(t *rapid.T) links.SourceKind {
	t.Helper()
	return rapid.SampledFrom(allSources()).Draw(t, "source").kind
}

func rapidConfidence(t *rapid.T) links.Confidence {
	t.Helper()
	return rapid.SampledFrom(allConfidences()).Draw(t, "confidence")
}

func rapidAuthority(t *rapid.T) links.Authority {
	t.Helper()
	return rapid.SampledFrom([]links.Authority{
		links.AuthorityAutomatic(), links.AuthorityExplicit(),
	}).Draw(t, "authority")
}

// snapVisitor captures the resulting state/provenance/directive of a transition.
type snapVisitor struct {
	state      links.State
	source     links.SourceKind
	confidence links.Confidence
	rejection  links.RejectionChange
}

func (v *snapVisitor) VisitTransition(state links.State, source links.SourceKind, confidence links.Confidence, rejection links.RejectionChange) {
	v.state, v.source, v.confidence, v.rejection = state, source, confidence, rejection
}

func snapshot(tr links.Transition) snapVisitor {
	var v snapVisitor
	tr.Accept(&v)
	return v
}

// modelState is the independent oracle's view of the persisted lifecycle.
type modelState int

const (
	modelMissing modelState = iota
	modelSuggested
	modelConfirmed
	modelRejected
)

func (m modelState) option() opt.Option[links.State] {
	switch m {
	case modelSuggested:
		return opt.Some(links.StateSuggested())
	case modelConfirmed:
		return opt.Some(links.StateConfirmed())
	case modelRejected:
		return opt.Some(links.StateRejected())
	default:
		return opt.None[links.State]()
	}
}

func stateOf(s links.State) modelState {
	switch {
	case s.IsSuggested():
		return modelSuggested
	case s.IsConfirmed():
		return modelConfirmed
	case s.IsRejected():
		return modelRejected
	default:
		return -1
	}
}

// oracleOutcome is what the reference rule says a decision must do.
type oracleOutcome struct {
	state   modelState
	write   bool
	blocked bool
	kept    bool
	clears  bool
	sets    bool
}

// oracleUpsert mirrors DecideUpsert from the documented state table. The
// target starts as InitialState(source) (only judge is suggested) and explicit
// authority force-confirms it.
func oracleUpsert(cur modelState, source links.SourceKind, authority links.Authority) oracleOutcome {
	target := links.InitialState(source)
	if authority.IsExplicit() {
		target = links.StateConfirmed()
	}
	targetConfirmed := target.IsConfirmed()
	switch cur {
	case modelRejected:
		if !authority.IsExplicit() {
			return oracleOutcome{state: modelRejected, blocked: true}
		}
		return oracleOutcome{state: modelConfirmed, write: true, clears: true}
	case modelConfirmed:
		if !authority.IsExplicit() {
			return oracleOutcome{state: modelConfirmed, kept: true}
		}
		return oracleOutcome{state: modelConfirmed, write: true, clears: true}
	case modelSuggested:
		if targetConfirmed {
			return oracleOutcome{state: modelConfirmed, write: true, clears: true}
		}
		return oracleOutcome{state: modelSuggested, write: true}
	default:
		if targetConfirmed {
			return oracleOutcome{state: modelConfirmed, write: true}
		}
		return oracleOutcome{state: modelSuggested, write: true}
	}
}

func oracleConfirm(cur modelState) oracleOutcome {
	switch cur {
	case modelRejected:
		return oracleOutcome{state: modelConfirmed, write: true, clears: true}
	case modelConfirmed:
		return oracleOutcome{state: modelConfirmed, write: true, clears: true}
	case modelSuggested:
		return oracleOutcome{state: modelConfirmed, write: true, clears: true}
	default:
		return oracleOutcome{state: modelConfirmed, write: true}
	}
}

func oracleReject(cur modelState) oracleOutcome {
	return oracleOutcome{
		state: modelRejected, write: true,
		sets: cur != modelRejected,
	}
}

// assertTransition checks one real Transition against the oracle outcome and
// the universal predicates every transition must satisfy.
func assertTransition(t *rapid.T, tr links.Transition, want oracleOutcome, where string) {
	t.Helper()
	snap := snapshot(tr)
	if got := stateOf(snap.state); got != want.state {
		t.Fatalf("%s: resulting state=%v, want %v", where, got, want.state)
	}
	if tr.ShouldWrite() != want.write {
		t.Fatalf("%s: ShouldWrite=%v, want %v", where, tr.ShouldWrite(), want.write)
	}
	if tr.BlockedByTombstone() != want.blocked {
		t.Fatalf("%s: BlockedByTombstone=%v, want %v", where, tr.BlockedByTombstone(), want.blocked)
	}
	if tr.PreservedConfirmed() != want.kept {
		t.Fatalf("%s: PreservedConfirmed=%v, want %v", where, tr.PreservedConfirmed(), want.kept)
	}
	if tr.ClearsRejection() != want.clears {
		t.Fatalf("%s: ClearsRejection=%v, want %v", where, tr.ClearsRejection(), want.clears)
	}
	if tr.SetsRejection() != want.sets {
		t.Fatalf("%s: SetsRejection=%v, want %v", where, tr.SetsRejection(), want.sets)
	}
	if tr.AllowsAutomation() != snap.state.AllowsAutomation() {
		t.Fatalf("%s: AllowsAutomation transition/state disagree", where)
	}
	if want.blocked && (!snap.state.IsRejected() || !snap.state.BlocksAutomaticWrite()) {
		t.Fatalf("%s: blocked transition must keep a blocking rejected state", where)
	}
	if want.kept && !snap.state.IsConfirmed() {
		t.Fatalf("%s: kept transition must keep a confirmed state", where)
	}
	if want.clears && tr.SetsRejection() {
		t.Fatalf("%s: a clearing transition must not also set the marker", where)
	}
}

// TestRapidLinkStateMachineSequenceReplay drives arbitrary operation sequences
// through the real deciders and a reference model, asserting every decision.
func TestRapidLinkStateMachineSequenceReplay(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var cur modelState
		steps := rapid.IntRange(1, 60).Draw(t, "steps")
		for i := 0; i < steps; i++ {
			op := rapid.IntRange(0, 2).Draw(t, "op")
			where := "step" + strconv.Itoa(i)
			switch op {
			case 0:
				source := rapidSourceKind(t)
				authority := rapidAuthority(t)
				confidence := rapidConfidence(t)
				tr := links.DecideUpsert(cur.option(), source, authority, confidence)
				want := oracleUpsert(cur, source, authority)
				assertTransition(t, tr, want, where+":upsert")
				cur = want.state
			case 1:
				source := rapidSourceKind(t)
				confidence := rapidConfidence(t)
				tr := links.DecideConfirm(cur.option(), source, confidence)
				want := oracleConfirm(cur)
				assertTransition(t, tr, want, where+":confirm")
				cur = want.state
			default:
				tr := links.DecideReject(cur.option())
				want := oracleReject(cur)
				assertTransition(t, tr, want, where+":reject")
				cur = want.state
			}
		}
	})
}

// TestRapidRejectedTombstoneBlocksEveryAutomaticWriter is the headline red
// line: once a row is rejected, every automatic upsert regardless of source
// or confidence is blocked and changes nothing; only explicit authority is
// the resurrection path and it clears the marker.
func TestRapidRejectedTombstoneBlocksEveryAutomaticWriter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prior := rapid.SampledFrom([]modelState{modelMissing, modelSuggested, modelConfirmed, modelRejected}).Draw(t, "prior")
		reject := links.DecideReject(prior.option())
		assertTransition(t, reject, oracleReject(prior), "reject")

		source := rapidSourceKind(t)
		confidence := rapidConfidence(t)
		auto := links.DecideUpsert(
			opt.Some(links.StateRejected()), source, links.AuthorityAutomatic(), confidence)
		if !auto.BlockedByTombstone() || auto.ShouldWrite() {
			t.Fatalf("automatic upsert on tombstone must block and not write: %+v", auto)
		}
		snap := snapshot(auto)
		if !snap.state.IsRejected() || auto.ClearsRejection() || auto.SetsRejection() {
			t.Fatalf("blocked upsert must preserve the tombstone and marker, got %+v", snap)
		}

		reviveSource := rapidSourceKind(t)
		revive := links.DecideUpsert(
			opt.Some(links.StateRejected()), reviveSource, links.AuthorityExplicit(), confidence)
		if !revive.ShouldWrite() || revive.BlockedByTombstone() || !revive.ClearsRejection() {
			t.Fatalf("explicit upsert must revive and clear the marker: block=%v write=%v clear=%v",
				revive.BlockedByTombstone(), revive.ShouldWrite(), revive.ClearsRejection())
		}
		if got := stateOf(snapshot(revive).state); got != modelConfirmed {
			t.Fatalf("revive state=%v, want confirmed", got)
		}

		confirm := links.DecideConfirm(opt.Some(links.StateRejected()), source, confidence)
		if !confirm.ShouldWrite() || !confirm.ClearsRejection() || !snapshot(confirm).state.IsConfirmed() {
			t.Fatal("DecideConfirm must revive a rejected link")
		}
	})
}

// TestRapidConfirmedNeverDowngraded pins the preservation rule across all
// automatic sources and confidence tiers.
func TestRapidConfirmedNeverDowngraded(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		source := rapidSourceKind(t)
		confidence := rapidConfidence(t)
		tr := links.DecideUpsert(
			opt.Some(links.StateConfirmed()), source, links.AuthorityAutomatic(), confidence)
		if !tr.PreservedConfirmed() || tr.ShouldWrite() || tr.BlockedByTombstone() {
			t.Fatalf("automatic upsert on confirmed must preserve without writing: %+v", tr)
		}
		snap := snapshot(tr)
		if !snap.state.IsConfirmed() || snap.state.AllowsAutomation() != true {
			t.Fatalf("preserved transition must stay confirmed and automation-ready: %+v", snap)
		}
	})
}

// TestRapidExplicitConfirmAlwaysConfirms checks DecideConfirm from every
// current state and any source/confidence.
func TestRapidExplicitConfirmAlwaysConfirms(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur := rapid.SampledFrom([]modelState{modelMissing, modelSuggested, modelConfirmed, modelRejected}).Draw(t, "cur")
		source := rapidSourceKind(t)
		confidence := rapidConfidence(t)
		tr := links.DecideConfirm(cur.option(), source, confidence)
		if !tr.ShouldWrite() {
			t.Fatalf("confirm from %v must write", cur)
		}
		if got := stateOf(snapshot(tr).state); got != modelConfirmed {
			t.Fatalf("confirm from %v produced state %v", cur, got)
		}
		if cur == modelRejected && !tr.ClearsRejection() {
			t.Fatal("confirm of a rejected link must clear the rejection marker")
		}
	})
}

// TestRapidRejectAlwaysTombstones checks DecideReject from every state.
func TestRapidRejectAlwaysTombstones(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur := rapid.SampledFrom([]modelState{modelMissing, modelSuggested, modelConfirmed, modelRejected}).Draw(t, "cur")
		tr := links.DecideReject(cur.option())
		if !tr.ShouldWrite() {
			t.Fatalf("reject from %v must write", cur)
		}
		if cur != modelRejected && !tr.SetsRejection() {
			t.Fatalf("reject from %v must set the marker", cur)
		}
		if cur == modelRejected && tr.SetsRejection() {
			t.Fatal("re-rejecting an already rejected row must keep the original timestamp")
		}
		snap := snapshot(tr)
		if !snap.state.IsRejected() || snap.state.AllowsAutomation() || !snap.state.BlocksAutomaticWrite() {
			t.Fatalf("reject must produce a blocking tombstone: %+v", snap.state)
		}
	})
}

// TestRapidSourceAuthorityClassification pins InitialState/DefaultAuthority
// for every closed source across randomized draws.
func TestRapidSourceAuthorityClassification(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		for _, s := range allSources() {
			initial := links.InitialState(s.kind)
			auth := links.DefaultAuthority(s.kind)
			if s.kind == links.SourceKindJudge() {
				if !initial.IsSuggested() {
					t.Fatal("judge must start suggested")
				}
			} else if !initial.IsConfirmed() {
				t.Fatalf("source %s must start confirmed", s.name)
			}
			if auth.IsExplicit() == s.kind.IsAutomatic() {
				t.Fatalf("authority/source mismatch for %s", s.name)
			}
		}
	})
}

// TestRapidConfidenceOrderIsStrictTotalOrder verifies the strength algebra:
// high > medium > low > none, with antisymmetry and transitivity.
func TestRapidConfidenceOrderIsStrictTotalOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		levels := allConfidences()
		for i, a := range levels {
			for j, b := range levels {
				ab := a.StrongerThan(b)
				ba := b.StrongerThan(a)
				switch {
				case i > j:
					if !ab || ba {
						t.Fatalf("expected level %d stronger than %d", i, j)
					}
				case i < j:
					if ab || !ba {
						t.Fatalf("expected level %d weaker than %d", i, j)
					}
				case ab || ba:
					t.Fatal("equal confidence must not be stronger than itself")
				}
			}
		}
		x := rapidConfidence(t)
		y := rapidConfidence(t)
		z := rapidConfidence(t)
		if x.StrongerThan(y) && y.StrongerThan(z) && !x.StrongerThan(z) {
			t.Fatal("confidence strength is not transitive")
		}
	})
}

// TestRapidClosedValueParseOutcomes parses every legal spelling and rejects
// invalid strings through the outcome failure channel.
func TestRapidClosedValueParseOutcomes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		states := []struct {
			raw  string
			want links.State
		}{
			{"suggested", links.StateSuggested()},
			{"confirmed", links.StateConfirmed()},
			{"rejected", links.StateRejected()},
		}
		for _, tc := range states {
			st, fail := outcome.Unpack(links.ParseState(tc.raw))
			if fail != nil {
				t.Fatalf("ParseState(%q) failed: %v", tc.raw, fail)
			}
			if st != tc.want {
				t.Fatalf("ParseState(%q) = %+v", tc.raw, st)
			}
		}
		for _, raw := range []string{"", "SUGGESTED", "pending", "confirmed ", "banana"} {
			if _, fail := outcome.Unpack(links.ParseState(raw)); fail == nil {
				t.Fatalf("ParseState(%q) must fail", raw)
			}
		}

		sources := map[string]links.SourceKind{
			"manual": links.SourceKindManual(), "url": links.SourceKindURL(),
			"judge": links.SourceKindJudge(), "forward": links.SourceKindForward(),
			"handoff": links.SourceKindHandoff(), "plan": links.SourceKindPlan(),
			"binding": links.SourceKindBinding(),
		}
		for raw, want := range sources {
			if got, fail := outcome.Unpack(links.ParseSourceKind(raw)); fail != nil || got != want {
				t.Fatalf("ParseSourceKind(%q) = %+v, %v", raw, got, fail)
			}
		}
		for _, raw := range []string{"", "MANUAL", "unknown"} {
			if _, fail := outcome.Unpack(links.ParseSourceKind(raw)); fail == nil {
				t.Fatalf("ParseSourceKind(%q) must fail", raw)
			}
		}

		confs := map[string]links.Confidence{
			"": links.ConfidenceNone(), "high": links.ConfidenceHigh(),
			"medium": links.ConfidenceMedium(), "low": links.ConfidenceLow(),
		}
		for raw, want := range confs {
			if got, fail := outcome.Unpack(links.ParseConfidence(raw)); fail != nil || got != want {
				t.Fatalf("ParseConfidence(%q) = %+v, %v", raw, got, fail)
			}
		}
		for _, raw := range []string{"HIGH", "very-high", "7"} {
			if _, fail := outcome.Unpack(links.ParseConfidence(raw)); fail == nil {
				t.Fatalf("ParseConfidence(%q) must fail", raw)
			}
		}
	})
}

// TestRapidParseFunctionsAreTotal over arbitrary strings: parse outcomes are
// values, never panics.
func TestRapidParseFunctionsAreTotal(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.String().Draw(t, "raw")
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Parse*(%q) panicked: %v", raw, r)
				}
			}()
			_, _ = outcome.Unpack(links.ParseState(raw))
			_, _ = outcome.Unpack(links.ParseSourceKind(raw))
			_, _ = outcome.Unpack(links.ParseConfidence(raw))
		}()
	})
}
