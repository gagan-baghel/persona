package linksadapt_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/links/linksadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

func TestStateAndConfidenceAdaptation(t *testing.T) {
	confirmed := opt.Fold(linksadapt.StateFromRaw("confirmed"),
		links.State.AllowsAutomation, func() bool { return false })
	if !confirmed {
		t.Fatal("confirmed row should allow automation")
	}
	for _, state := range []string{"suggested", "rejected", "", "bogus"} {
		allowed := opt.Fold(linksadapt.StateFromRaw(state),
			links.State.AllowsAutomation, func() bool { return false })
		if allowed {
			t.Fatalf("state %q unexpectedly allowed automation", state)
		}
	}
	if !opt.Fold(linksadapt.StateFromRaw("rejected"),
		links.State.IsRejected, func() bool { return false }) {
		t.Fatal("rejected link did not adapt as rejected")
	}
	if got := linksadapt.ConfidenceFromRaw(" HIGH "); got != links.ConfidenceHigh() {
		t.Fatalf("ConfidenceFromRaw(HIGH) = %v", got)
	}
	if got := linksadapt.ConfidenceFromRaw("unknown"); got != links.ConfidenceNone() {
		t.Fatalf("ConfidenceFromRaw(unknown) = %v", got)
	}
	if got := linksadapt.WireStateFromRaw(""); got != assistantwire.TaskLinkStateConfirmed {
		t.Fatalf("WireStateFromRaw(empty) = %q, want confirmed", got)
	}
	if got := linksadapt.WireStateFromRaw("suggested"); got != assistantwire.TaskLinkStateSuggested {
		t.Fatalf("WireStateFromRaw(suggested) = %q", got)
	}
	if got := linksadapt.WireStateFromRaw("rejected"); got != "" {
		t.Fatalf("WireStateFromRaw(rejected) = %q, want empty", got)
	}
	if got := linksadapt.WireSourceKindFromRaw(""); got != assistantwire.TaskLinkSourceManual {
		t.Fatalf("WireSourceKindFromRaw(empty) = %q, want manual", got)
	}
	if got := linksadapt.WireSourceKindFromRaw("judge"); got != assistantwire.TaskLinkSourceJudge {
		t.Fatalf("WireSourceKindFromRaw(judge) = %q", got)
	}
	if got := linksadapt.WireSourceKindFromRaw("bogus"); got != "" {
		t.Fatalf("WireSourceKindFromRaw(bogus) = %q, want empty", got)
	}
	if got := linksadapt.WireConfidenceFromRaw("medium"); got != assistantwire.TaskLinkConfidenceMedium {
		t.Fatalf("WireConfidenceFromRaw(medium) = %q", got)
	}
	if got := linksadapt.WireConfidenceFromRaw(""); got != "" {
		t.Fatalf("WireConfidenceFromRaw(empty) = %q, want empty", got)
	}
	if !(links.ConfidenceHigh().StrongerThan(links.ConfidenceMedium()) &&
		links.ConfidenceMedium().StrongerThan(links.ConfidenceLow()) &&
		links.ConfidenceLow().StrongerThan(links.ConfidenceNone())) {
		t.Fatal("Confidence.StrongerThan order is not strictly decreasing")
	}
}

func TestGovernedRecordAndTransitionAdaptation(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	rec := linksadapt.GovernedRecord(links.SourceKindJudge(), links.ConfidenceHigh())
	if rec.State != "suggested" || rec.SourceKind != "judge" || rec.Confidence != "high" || rec.RejectedAt != nil {
		t.Fatalf("GovernedRecord(judge): %+v", rec)
	}
	rejected := linksadapt.TransitionRecord(links.DecideReject(opt.Some(links.StateSuggested())), opt.None[instant.Instant](), instant.At(now))
	if rejected.State != "rejected" || rejected.RejectedAt == nil || !rejected.RejectedAt.Equal(now) {
		t.Fatalf("TransitionRecord(reject): %+v", rejected)
	}
	revived := linksadapt.TransitionRecord(
		links.DecideConfirm(opt.Some(links.StateRejected()), links.SourceKindManual(), links.ConfidenceNone()),
		opt.Some(instant.At(*rejected.RejectedAt)), instant.At(now.Add(time.Minute)),
	)
	if revived.State != "confirmed" || revived.RejectedAt != nil || revived.SourceKind != "manual" {
		t.Fatalf("TransitionRecord(confirm): %+v", revived)
	}
}
