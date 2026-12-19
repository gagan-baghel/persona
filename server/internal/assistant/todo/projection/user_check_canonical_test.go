package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/state"
	"github.com/nwverse/persona/server/internal/assistant/todo/state/stateadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// userCheckCanonicalRow is an open to-do whose canonical row is held for review (needs_review), with the given review
// ledger: the shape the legacy adapter writes for user_check and for a supervisor's pending review alike.
func userCheckCanonicalRow(t *testing.T, sv *Supervision) Facts {
	t.Helper()
	var completion state.LegacyCompletion
	var activity state.LegacyActivity
	snapshot, err := stateadapt.Restore(stateadapt.Record{Lifecycle: "open", ExecutionState: "needs_review"}, completion, activity)
	if err != nil {
		t.Fatal(err)
	}
	canonical := stateadapt.DisplayOf(snapshot)
	return Facts{ID: "todo_verify", Origin: "conv_lead", CreatedAt: hours(-96), UpdatedAt: hours(-72),
		Canonical: &canonical, Supervision: sv,
		Agents: []Agent{{MachineID: "computer", SessionID: "worker", Title: "Report"}}}
}

func projectOne(f Facts, now time.Time) (assistantwire.TodoSummary, string) {
	var view assistantwire.TodoSummary
	var board string
	VisitRows([]Facts{f}, now, func(_ int, v assistantwire.TodoSummary, _ *assistantwire.TodoWait, section string, _ assistantwire.TodoBlockerID) {
		view, board = v, section
	})
	return view, board
}

// An accepted to-do left to the owner to verify (user_check) with nothing working on it reads as finished work, as
// its journey reads verify_work: never Working / persona_working, and never red Needs you (#29491, #15680). Unseen it
// is Just finished; seen, it stays there for a day, then it is a To do to tick.
func TestCanonicalUserCheckWithoutActiveRunReadsFinished(t *testing.T) {
	acceptedAt := hours(-72)
	f := userCheckCanonicalRow(t, &Supervision{State: reviewUserCheck, UpdatedAt: acceptedAt,
		Reviews: []Review{{Verdict: reviewAccepted, At: acceptedAt}}})
	f.Sessions = []proto.Session{{MachineID: "computer", SessionID: "worker", Status: proto.StatusIdle, StateSince: hours(-73)}}
	notWorking := func(name string, v assistantwire.TodoSummary) {
		t.Helper()
		if v.Phase == assistantwire.TodoPhaseWorking || v.Section == assistantwire.TodoListSectionWorking ||
			v.Reason == assistantwire.TodoReasonPersonaWorking || v.Section == assistantwire.TodoListSectionNeedsYou ||
			v.Phase == assistantwire.TodoPhaseNeedsYou {
			t.Fatalf("%s: personal verification reads as %s/%s/%s", name, v.Phase, v.Section, v.Reason)
		}
		if c := Counts([]Facts{f}, []assistantwire.TodoSummary{v}); c.NeedsYou != 0 {
			t.Fatalf("%s: counts = %+v, want NeedsYou=0", name, c)
		}
	}

	v, board := projectOne(f, testNow)
	notWorking("unseen", v)
	if v.Phase != assistantwire.TodoPhaseReady || v.Section != assistantwire.TodoListSectionJustFinished ||
		v.Reason != assistantwire.TodoReasonFinishedUnseen || v.Seen || !v.Since.Equal(acceptedAt) ||
		v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyAccepted) ||
		board != string(assistantwire.TodoBoardSectionKeyPendingReview) {
		t.Fatalf("unseen user_check = %s/%+v, want board pending_review, list just_finished/finished_unseen since %s", board, v, acceptedAt)
	}

	seenAt := hours(-2)
	f.SeenAt = &seenAt
	v, board = projectOne(f, testNow)
	notWorking("seen today", v)
	if v.Section != assistantwire.TodoListSectionJustFinished || v.Reason != assistantwire.TodoReasonFinishedRecent ||
		!v.Seen || !v.NextChangeAt.Equal(seenAt.Add(justFinishedFor)) || board != string(assistantwire.TodoBoardSectionKeyPendingReview) {
		t.Fatalf("user_check seen today = %s/%+v, want just_finished/finished_recent until %s", board, v, seenAt.Add(justFinishedFor))
	}

	seenAt = hours(-30)
	f.SeenAt = &seenAt
	v, board = projectOne(f, testNow)
	notWorking("seen yesterday", v)
	if v.Phase != assistantwire.TodoPhaseTodo || v.Section != assistantwire.TodoListSectionTodo ||
		v.Reason != assistantwire.TodoReasonFinishedSeen || !v.Seen || !v.Since.Equal(acceptedAt) ||
		v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyFinishedSeen) || board != string(assistantwire.TodoBoardSectionKeyTodo) {
		t.Fatalf("user_check seen a day ago = %s/%+v, want todo/finished_seen", board, v)
	}
}

// A supervisor's own pending review on the same canonical row is Persona's work: it stays Working / persona_working.
func TestCanonicalSupervisorPendingReviewStaysWorking(t *testing.T) {
	pending := hours(-1)
	f := userCheckCanonicalRow(t, &Supervision{State: reviewPending, UpdatedAt: pending, PendingSince: &pending})
	v, board := projectOne(f, testNow)
	if v.Phase != assistantwire.TodoPhaseWorking || v.Section != assistantwire.TodoListSectionWorking ||
		v.Reason != assistantwire.TodoReasonPersonaWorking || board != string(assistantwire.TodoBoardSectionKeyPendingReview) ||
		v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyPersonaWorking) {
		t.Fatalf("supervisor pending review = %s/%+v, want board pending_review, list working/persona_working", board, v)
	}
}

// Later work on an accepted user_check to-do that is live again is not hidden: it still reads as working.
func TestCanonicalUserCheckWithActiveRunStaysWorking(t *testing.T) {
	acceptedAt := hours(-72)
	f := userCheckCanonicalRow(t, &Supervision{State: reviewUserCheck, UpdatedAt: acceptedAt,
		Reviews: []Review{{Verdict: reviewAccepted, At: acceptedAt}}})
	f.Sessions = []proto.Session{{MachineID: "computer", SessionID: "worker", Status: proto.StatusWorking, StateSince: hours(-1)}}
	if v, board := projectOne(f, testNow); v.Phase != assistantwire.TodoPhaseWorking || v.Section != assistantwire.TodoListSectionWorking ||
		board != string(assistantwire.TodoBoardSectionKeyPendingReview) {
		t.Fatalf("user_check with a working run = %s/%+v, want working", board, v)
	}

	f.Sessions = nil
	f.ExternalRun = &assistantwire.TodoExternalRun{Status: assistantwire.TodoExternalRunStatusRunning, Source: "ci", UpdatedAt: hours(-1)}
	if v, _ := projectOne(f, testNow); v.Section != assistantwire.TodoListSectionWorking {
		t.Fatalf("user_check with a running external run = %+v, want working", v)
	}
}

// Left to the owner to verify but not accepted (no review yet, or a later review that is not an acceptance), the work
// is not finished: the canonical list keeps reading it as Persona working, and the legacy list does not read it as
// finished either. Only an accepted review makes a user_check to-do finished work, in both projections.
func TestUserCheckWithoutAcceptedReviewIsNotFinished(t *testing.T) {
	for name, sv := range map[string]*Supervision{
		"no review": {State: reviewUserCheck, UpdatedAt: hours(-72)},
		"not accepted since": {State: reviewUserCheck, UpdatedAt: hours(-72),
			Reviews: []Review{{Verdict: reviewAccepted, At: hours(-96)}, {Verdict: "rework", At: hours(-72)}}},
	} {
		f := userCheckCanonicalRow(t, sv)
		f.Sessions = []proto.Session{{MachineID: "computer", SessionID: "worker", Status: proto.StatusIdle, StateSince: hours(-73)}}
		v, board := projectOne(f, testNow)
		if v.Phase != assistantwire.TodoPhaseWorking || v.Section != assistantwire.TodoListSectionWorking ||
			v.Reason != assistantwire.TodoReasonPersonaWorking || board != string(assistantwire.TodoBoardSectionKeyPendingReview) ||
			v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyPersonaWorking) {
			t.Fatalf("%s: canonical user_check = %s/%+v, want board pending_review, list working/persona_working", name, board, v)
		}

		legacy := f
		legacy.Canonical = nil
		v, _ = projectOne(legacy, testNow)
		if v.Phase == assistantwire.TodoPhaseReady || v.Phase == assistantwire.TodoPhaseDone ||
			v.Section == assistantwire.TodoListSectionJustFinished || v.Reason == assistantwire.TodoReasonFinishedUnseen ||
			v.Reason == assistantwire.TodoReasonFinishedRecent || v.Reason == assistantwire.TodoReasonFinishedSeen ||
			v.Line != nil && (v.Line.Key == string(assistantwire.TodoLineKeyAccepted) || v.Line.Key == string(assistantwire.TodoLineKeyFinished)) {
			t.Fatalf("%s: legacy user_check reads as finished work: %+v", name, v)
		}
	}
}
