package links_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func TestStateParsingAndAutomationGate(t *testing.T) {
	for _, tc := range []struct {
		raw       string
		want      links.State
		automated bool
		rejected  bool
		suggested bool
	}{
		{"suggested", links.StateSuggested(), false, false, true},
		{"confirmed", links.StateConfirmed(), true, false, false},
		{"rejected", links.StateRejected(), false, true, false},
	} {
		got, fail := outcome.Unpack(links.ParseState(tc.raw))
		if fail != nil || got != tc.want {
			t.Fatalf("ParseState(%q) = (%v, %v), want %v", tc.raw, got, fail, tc.want)
		}
		if got.AllowsAutomation() != tc.automated {
			t.Errorf("%q.AllowsAutomation() = %v, want %v", tc.raw, got.AllowsAutomation(), tc.automated)
		}
		if got.IsRejected() != tc.rejected || got.BlocksAutomaticWrite() != tc.rejected {
			t.Errorf("%q rejection predicates mismatch", tc.raw)
		}
		if got.IsSuggested() != tc.suggested || got.IsConfirmed() != tc.automated {
			t.Errorf("%q state predicates mismatch", tc.raw)
		}
	}
	for _, bad := range []string{"", "active", "CONFIRMED", "unknown"} {
		if _, fail := outcome.Unpack(links.ParseState(bad)); fail == nil {
			t.Errorf("ParseState(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestInitialStateAndDefaultAuthority(t *testing.T) {
	for _, tc := range []struct {
		raw       string
		wantState links.State
		wantAuth  links.Authority
	}{
		{"manual", links.StateConfirmed(), links.AuthorityExplicit()},
		{"plan", links.StateConfirmed(), links.AuthorityExplicit()},
		{"handoff", links.StateConfirmed(), links.AuthorityExplicit()},
		{"binding", links.StateConfirmed(), links.AuthorityExplicit()},
		{"url", links.StateConfirmed(), links.AuthorityAutomatic()},
		{"forward", links.StateConfirmed(), links.AuthorityAutomatic()},
		{"judge", links.StateSuggested(), links.AuthorityAutomatic()},
	} {
		src, fail := outcome.Unpack(links.ParseSourceKind(tc.raw))
		if fail != nil {
			t.Fatalf("ParseSourceKind(%q): %v", tc.raw, fail)
		}
		if got := links.InitialState(src); got != tc.wantState {
			t.Errorf("InitialState(%q) = %v, want %v", tc.raw, got, tc.wantState)
		}
		if got := links.DefaultAuthority(src); got != tc.wantAuth {
			t.Errorf("DefaultAuthority(%q) = %v, want %v", tc.raw, got, tc.wantAuth)
		}
	}
	if _, fail := outcome.Unpack(links.ParseSourceKind("inferred")); fail == nil {
		t.Fatal("ParseSourceKind(inferred) unexpectedly succeeded")
	}
}

func TestConfidenceParsing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want links.Confidence
	}{
		{"", links.ConfidenceNone()},
		{"high", links.ConfidenceHigh()},
		{"medium", links.ConfidenceMedium()},
		{"low", links.ConfidenceLow()},
	} {
		got, fail := outcome.Unpack(links.ParseConfidence(tc.raw))
		if fail != nil || got != tc.want {
			t.Fatalf("ParseConfidence(%q) = (%v, %v), want %v", tc.raw, got, fail, tc.want)
		}
	}
	if _, fail := outcome.Unpack(links.ParseConfidence("certain")); fail == nil {
		t.Fatal("ParseConfidence(certain) unexpectedly succeeded")
	}
}

func TestDecideUpsertStateMachine(t *testing.T) {
	// 1. Judge on empty creates suggested (no automation).
	tr := links.DecideUpsert(opt.None[links.State](), links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh())
	if !tr.ShouldWrite() || tr.AllowsAutomation() || tr.BlockedByTombstone() || tr.PreservedConfirmed() {
		t.Fatalf("judge on none: unexpected transition")
	}

	// 2. Automatic writers (judge, url, forward) NEVER resurrect a rejected tombstone.
	for _, src := range []links.SourceKind{links.SourceKindJudge(), links.SourceKindURL(), links.SourceKindForward()} {
		tr := links.DecideUpsert(opt.Some(links.StateRejected()), src, links.AuthorityAutomatic(), links.ConfidenceHigh())
		if tr.ShouldWrite() || !tr.BlockedByTombstone() || tr.AllowsAutomation() || tr.ClearsRejection() {
			t.Fatalf("automatic %v resurrected tombstone", src)
		}
	}

	// 3. Explicit confirm / manual / plan revives a rejected tombstone to confirmed and clears rejected_at.
	for _, src := range []links.SourceKind{links.SourceKindManual(), links.SourceKindPlan()} {
		tr := links.DecideUpsert(opt.Some(links.StateRejected()), src, links.AuthorityExplicit(), links.ConfidenceNone())
		if !tr.ShouldWrite() || !tr.AllowsAutomation() || !tr.ClearsRejection() || tr.BlockedByTombstone() {
			t.Fatalf("explicit %v did not revive tombstone", src)
		}
	}

	// 4. Confirmed link is NEVER downgraded to suggested by judge or overwritten by automatic pass.
	for _, src := range []links.SourceKind{links.SourceKindJudge(), links.SourceKindURL(), links.SourceKindForward()} {
		tr := links.DecideUpsert(opt.Some(links.StateConfirmed()), src, links.AuthorityAutomatic(), links.ConfidenceLow())
		if tr.ShouldWrite() || !tr.PreservedConfirmed() || !tr.AllowsAutomation() {
			t.Fatalf("automatic %v altered confirmed link", src)
		}
	}

	// 5. URL match promotes suggested -> confirmed.
	tr = links.DecideUpsert(opt.Some(links.StateSuggested()), links.SourceKindURL(), links.AuthorityAutomatic(), links.ConfidenceNone())
	if !tr.ShouldWrite() || !tr.AllowsAutomation() || tr.BlockedByTombstone() {
		t.Fatal("url match did not promote suggested to confirmed")
	}

	// 6. Confirm promotes suggested -> confirmed; reject sets tombstone timestamp once.
	tr = links.DecideConfirm(opt.Some(links.StateSuggested()), links.SourceKindJudge(), links.ConfidenceHigh())
	if !tr.ShouldWrite() || !tr.AllowsAutomation() || !tr.ClearsRejection() {
		t.Fatal("confirm did not promote suggested")
	}
	rejNew := links.DecideReject(opt.None[links.State]())
	if !rejNew.ShouldWrite() || !rejNew.SetsRejection() || rejNew.AllowsAutomation() {
		t.Fatal("reject on none did not set tombstone")
	}
	rejAgain := links.DecideReject(opt.Some(links.StateRejected()))
	if !rejAgain.ShouldWrite() || rejAgain.SetsRejection() || rejAgain.ClearsRejection() || rejAgain.AllowsAutomation() {
		t.Fatal("repeat reject must preserve original rejected_at")
	}
}

func raisesDefect(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if _, ok := r.(defect.Defect); !ok {
			t.Fatalf("raised %v, want defect.Defect", r)
		}
	}()
	fn()
}

func TestZeroValuesRaiseDefect(t *testing.T) {
	var zeroState links.State
	var zeroSource links.SourceKind
	var zeroAuth links.Authority
	var zeroConf links.Confidence
	var zeroTr links.Transition

	for name, fn := range map[string]func(){
		"State.AllowsAutomation": func() { _ = zeroState.AllowsAutomation() },
		"State.IsRejected":       func() { _ = zeroState.IsRejected() },
		"InitialState":           func() { _ = links.InitialState(zeroSource) },
		"DefaultAuthority":       func() { _ = links.DefaultAuthority(zeroSource) },
		"Authority.IsExplicit":   func() { _ = zeroAuth.IsExplicit() },
		"DecideUpsert.zeroConf": func() {
			_ = links.DecideUpsert(opt.None[links.State](), links.SourceKindManual(), links.AuthorityExplicit(), zeroConf)
		},
		"Transition.ShouldWrite": func() { _ = zeroTr.ShouldWrite() },
	} {
		t.Run(name, func(t *testing.T) {
			raisesDefect(t, fn)
		})
	}
}
