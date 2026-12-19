package linksadapt_test

// Property and round-trip tests for the task-link storage adapter.
//
// The adapter is the only place that converts core closed values to and from
// persisted strings and wire enums. These tests prove, over randomized closed
// values and arbitrary raw strings:
//
//   - every core state/source/confidence projects to its exact storage and
//     wire spelling, and the storage spelling parses back to the same value;
//   - raw -> core -> wire projection is faithful for legal spellings and
//     fail-closed (None / empty wire) for illegal ones;
//   - GovernedRecord's initial lifecycle matches the core InitialState rule;
//   - TransitionRecord applies the rejection directive to RejectedAt exactly
//     once (set / keep / clear) and preserves source/confidence projection.

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/links/linksadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"pgregory.net/rapid"
)

type stateCase struct {
	core links.State
	raw  string
	wire assistantwire.TaskLinkState
}

func stateCases() []stateCase {
	return []stateCase{
		{links.StateSuggested(), "suggested", assistantwire.TaskLinkStateSuggested},
		{links.StateConfirmed(), "confirmed", assistantwire.TaskLinkStateConfirmed},
		{links.StateRejected(), "rejected", ""}, // rejected is intentionally absent from the active wire enum
	}
}

type sourceCase struct {
	core links.SourceKind
	raw  string
	wire assistantwire.TaskLinkSourceKind
}

func sourceCases() []sourceCase {
	return []sourceCase{
		{links.SourceKindManual(), "manual", assistantwire.TaskLinkSourceManual},
		{links.SourceKindURL(), "url", assistantwire.TaskLinkSourceURL},
		{links.SourceKindJudge(), "judge", assistantwire.TaskLinkSourceJudge},
		{links.SourceKindForward(), "forward", assistantwire.TaskLinkSourceForward},
		{links.SourceKindHandoff(), "handoff", assistantwire.TaskLinkSourceHandoff},
		{links.SourceKindPlan(), "plan", assistantwire.TaskLinkSourcePlan},
		{links.SourceKindBinding(), "binding", assistantwire.TaskLinkSourceBinding},
	}
}

type confCase struct {
	core links.Confidence
	raw  string
	wire assistantwire.TaskLinkConfidence
}

func confCases() []confCase {
	return []confCase{
		{links.ConfidenceNone(), "", ""},
		{links.ConfidenceLow(), "low", assistantwire.TaskLinkConfidenceLow},
		{links.ConfidenceMedium(), "medium", assistantwire.TaskLinkConfidenceMedium},
		{links.ConfidenceHigh(), "high", assistantwire.TaskLinkConfidenceHigh},
	}
}

// TestRapidCoreToStorageWireRoundTrip checks each closed value projects to
// the documented spellings and parses back identically.
func TestRapidCoreToStorageWireRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		for _, tc := range stateCases() {
			if got := linksadapt.WireState(tc.core); got != tc.wire {
				t.Fatalf("WireState(%v) = %q, want %q", tc.core, got, tc.wire)
			}
			parsed := linksadapt.StateFromRaw(tc.raw)
			var zeroState links.State
			got := opt.Fold(parsed, func(s links.State) links.State { return s }, func() links.State { return zeroState })
			if got != tc.core {
				t.Fatalf("StateFromRaw(%q) = %+v, want %+v", tc.raw, got, tc.core)
			}
		}
		for _, tc := range sourceCases() {
			if got := linksadapt.WireSourceKind(tc.core); got != tc.wire {
				t.Fatalf("WireSourceKind(%v) = %q, want %q", tc.core, got, tc.wire)
			}
			parsed := linksadapt.SourceKindFromRaw(tc.raw)
			var zeroSource links.SourceKind
			if got := opt.Fold(parsed, func(s links.SourceKind) links.SourceKind { return s }, func() links.SourceKind { return zeroSource }); got != tc.core {
				t.Fatalf("SourceKindFromRaw(%q) round trip = %+v", tc.raw, got)
			}
		}
		for _, tc := range confCases() {
			if got := linksadapt.WireConfidence(tc.core); got != tc.wire {
				t.Fatalf("WireConfidence(%v) = %q, want %q", tc.core, got, tc.wire)
			}
			if got := linksadapt.ConfidenceFromRaw(tc.raw); got != tc.core {
				t.Fatalf("ConfidenceFromRaw(%q) = %+v, want %+v", tc.raw, got, tc.core)
			}
			if got := linksadapt.WireConfidenceFromRaw(tc.raw); got != tc.wire {
				t.Fatalf("WireConfidenceFromRaw(%q) = %q, want %q", tc.raw, got, tc.wire)
			}
		}
	})
}

// TestRapidRawProjectionIsFailClosed checks arbitrary raw strings: blank
// raw keeps the documented legacy default, legal spellings project, and
// illegal non-blank strings collapse to empty rather than forging a value.
func TestRapidRawProjectionIsFailClosed(t *testing.T) {
	knownRaw := []string{
		"", " ", "\t",
		"suggested", "confirmed", "rejected", " rejected ", "REJECTED",
		"manual", "url", "judge", "high", "low", "bogus",
	}
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.OneOf(rapid.SampledFrom(knownRaw), rapid.String()).Draw(t, "raw")
		blank := strings.TrimSpace(raw) == ""

		if blank {
			if got := linksadapt.WireStateFromRaw(raw); got != assistantwire.TaskLinkStateConfirmed {
				t.Fatalf("blank state raw %q must default to confirmed, got %q", raw, got)
			}
			if got := linksadapt.WireSourceKindFromRaw(raw); got != assistantwire.TaskLinkSourceManual {
				t.Fatalf("blank source raw %q must default to manual, got %q", raw, got)
			}
			return
		}

		opt.Fold(linksadapt.StateFromRaw(raw), func(st links.State) struct{} {
			want := linksadapt.WireState(st)
			if got := linksadapt.WireStateFromRaw(raw); got != want {
				t.Fatalf("legal state raw %q projected to %q, want %q", raw, got, want)
			}
			if st.IsRejected() {
				if want != "" {
					t.Fatalf("rejected state raw %q must project to empty wire, got %q", raw, want)
				}
			} else if want == "" {
				t.Fatalf("active state raw %q projected to empty wire", raw)
			}
			return struct{}{}
		}, func() struct{} {
			if got := linksadapt.WireStateFromRaw(raw); got != "" {
				t.Fatalf("invalid state raw %q projected to wire %q", raw, got)
			}
			return struct{}{}
		})

		if opt.Fold(linksadapt.SourceKindFromRaw(raw), func(links.SourceKind) bool { return true }, func() bool { return false }) {
			if got := linksadapt.WireSourceKindFromRaw(raw); got == "" {
				t.Fatalf("legal source raw %q projected to empty wire", raw)
			}
		} else if got := linksadapt.WireSourceKindFromRaw(raw); got != "" {
			t.Fatalf("invalid source raw %q projected to non-empty wire %q", raw, got)
		}

		// Confidence never fails: invalid input maps to none -> empty wire.
		conf := linksadapt.ConfidenceFromRaw(raw)
		if got := linksadapt.WireConfidence(conf); got != linksadapt.WireConfidenceFromRaw(raw) {
			t.Fatalf("confidence projection mismatch for %q", raw)
		}
	})
}

// TestRapidGovernedRecordMatchesInitialState verifies GovernedRecord carries
// exactly InitialState(source) and the source/confidence spellings.
func TestRapidGovernedRecordMatchesInitialState(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		source := rapid.SampledFrom(sourceCases()).Draw(t, "source").core
		conf := rapid.SampledFrom(confCases()).Draw(t, "confidence").core
		rec := linksadapt.GovernedRecord(source, conf)

		if rec.State != mapStateRaw(links.InitialState(source)) {
			t.Fatalf("GovernedRecord state=%q, want %q", rec.State, mapStateRaw(links.InitialState(source)))
		}
		if rec.SourceKind != mapSourceRaw(source) {
			t.Fatalf("GovernedRecord source=%q, want %q", rec.SourceKind, mapSourceRaw(source))
		}
		if rec.Confidence != mapConfRaw(conf) {
			t.Fatalf("GovernedRecord confidence=%q, want %q", rec.Confidence, mapConfRaw(conf))
		}
		if rec.RejectedAt != nil {
			t.Fatal("a newly governed record must not carry a rejection timestamp")
		}
	})
}

func mapStateRaw(s links.State) string {
	switch {
	case s.IsSuggested():
		return "suggested"
	case s.IsConfirmed():
		return "confirmed"
	case s.IsRejected():
		return "rejected"
	default:
		return ""
	}
}

func mapSourceRaw(k links.SourceKind) string {
	switch {
	case k == links.SourceKindManual():
		return "manual"
	case k == links.SourceKindURL():
		return "url"
	case k == links.SourceKindJudge():
		return "judge"
	case k == links.SourceKindForward():
		return "forward"
	case k == links.SourceKindHandoff():
		return "handoff"
	case k == links.SourceKindPlan():
		return "plan"
	case k == links.SourceKindBinding():
		return "binding"
	default:
		return ""
	}
}

func mapConfRaw(c links.Confidence) string {
	switch c {
	case links.ConfidenceHigh():
		return "high"
	case links.ConfidenceMedium():
		return "medium"
	case links.ConfidenceLow():
		return "low"
	default:
		return ""
	}
}

// TestRapidTransitionRecordRejectionDirective drives the adapter over all
// decider outcomes and checks RejectedAt handling against the directive.
func TestRapidTransitionRecordRejectionDirective(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
		nowInstant := instant.At(now)
		earlier := now.Add(-time.Hour)
		existing := instant.At(earlier)

		// Fresh reject with no existing timestamp sets it to now.
		fresh := linksadapt.TransitionRecord(
			links.DecideReject(opt.None[links.State]()),
			opt.None[instant.Instant](), nowInstant)
		if fresh.State != "rejected" || fresh.RejectedAt == nil || !fresh.RejectedAt.Equal(now) {
			t.Fatalf("fresh reject record = %+v, want rejected at now", fresh)
		}

		// Re-reject keeps the existing timestamp rather than stamping now.
		reReject := linksadapt.TransitionRecord(
			links.DecideReject(opt.Some(links.StateRejected())),
			opt.Some(existing), nowInstant)
		if reReject.RejectedAt == nil || !reReject.RejectedAt.Equal(earlier) {
			t.Fatalf("re-reject must keep existing timestamp, got %+v", reReject.RejectedAt)
		}

		// Explicit confirm/revive clears the timestamp.
		revive := linksadapt.TransitionRecord(
			links.DecideConfirm(opt.Some(links.StateRejected()), links.SourceKindManual(), links.ConfidenceNone()),
			opt.Some(existing), nowInstant)
		if revive.State != "confirmed" || revive.RejectedAt != nil {
			t.Fatalf("revive record = %+v, want confirmed with nil RejectedAt", revive)
		}

		// Automatic blocked tombstone keeps the existing timestamp untouched.
		blocked := links.DecideUpsert(opt.Some(links.StateRejected()),
			links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh())
		blockedRec := linksadapt.TransitionRecord(blocked, opt.Some(existing), nowInstant)
		if blockedRec.State != "rejected" || blockedRec.RejectedAt == nil || !blockedRec.RejectedAt.Equal(earlier) {
			t.Fatalf("blocked record must preserve tombstone timestamp: %+v", blockedRec)
		}
		if blockedRec.SourceKind != "judge" || blockedRec.Confidence != "high" {
			t.Fatalf("blocked record must carry the attempted provenance: %+v", blockedRec)
		}

		// A record with no prior timestamp and a keep directive stays nil.
		kept := links.DecideUpsert(opt.Some(links.StateSuggested()),
			links.SourceKindURL(), links.AuthorityAutomatic(), links.ConfidenceMedium())
		keptRec := linksadapt.TransitionRecord(kept, opt.None[instant.Instant](), nowInstant)
		if keptRec.RejectedAt != nil {
			t.Fatalf("keep directive without existing timestamp must stay nil: %+v", keptRec)
		}
	})
}

// TestRapidTransitionRecordProjectionRoundTrip checks the record's state and
// provenance strings always parse back to the same closed values.
func TestRapidTransitionRecordProjectionRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cur := rapid.SampledFrom([]links.State{
			links.StateSuggested(), links.StateConfirmed(), links.StateRejected(),
		}).Draw(t, "cur")
		source := rapid.SampledFrom(sourceCases()).Draw(t, "source").core
		conf := rapid.SampledFrom(confCases()).Draw(t, "conf").core
		auth := rapid.SampledFrom([]links.Authority{
			links.AuthorityAutomatic(), links.AuthorityExplicit(),
		}).Draw(t, "auth")
		tr := links.DecideUpsert(opt.Some(cur), source, auth, conf)
		rec := linksadapt.TransitionRecord(tr, opt.None[instant.Instant](), instant.At(time.Now().UTC()))

		if rec.SourceKind != mapSourceRaw(snapshotSource(tr)) {
			t.Fatalf("record source %q disagrees with transition source", rec.SourceKind)
		}
		if rec.Confidence != mapConfRaw(snapshotConf(tr)) {
			t.Fatalf("record confidence %q disagrees with transition confidence", rec.Confidence)
		}
		if rec.State != mapStateRaw(snapshotState(tr)) {
			t.Fatalf("record state %q disagrees with transition state", rec.State)
		}
	})
}

type trSnap struct {
	state      links.State
	source     links.SourceKind
	confidence links.Confidence
}

func snapshotTransition(tr links.Transition) trSnap {
	var v transitionCapture
	tr.Accept(&v)
	return trSnap{v.state, v.source, v.confidence}
}

type transitionCapture struct {
	state      links.State
	source     links.SourceKind
	confidence links.Confidence
}

func (v *transitionCapture) VisitTransition(s links.State, k links.SourceKind, c links.Confidence, _ links.RejectionChange) {
	v.state, v.source, v.confidence = s, k, c
}

func snapshotSource(tr links.Transition) links.SourceKind { return snapshotTransition(tr).source }
func snapshotConf(tr links.Transition) links.Confidence   { return snapshotTransition(tr).confidence }
func snapshotState(tr links.Transition) links.State       { return snapshotTransition(tr).state }
