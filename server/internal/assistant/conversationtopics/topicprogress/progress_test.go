package topicprogress

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

type testSourceIndex struct {
	history    map[string]bool
	current    map[string]db.AssistantConversationTopicRow
	references map[string]string
}

func (s testSourceIndex) NonWritableExisting(assistantwire.ConversationTopicID) bool { return false }
func (s testSourceIndex) ExistingSource(assistantwire.ConversationItemID) (assistantwire.ConversationTopicID, bool) {
	return "", false
}
func (s testSourceIndex) CurrentTopics() map[string]db.AssistantConversationTopicRow {
	return s.current
}
func (s testSourceIndex) Resolve(candidate assistantwire.ConversationTopicModelTopic) (string, bool) {
	raw := string(candidate.SourceItemID)
	if resolved, ok := s.references[raw]; ok {
		return resolved, true
	}
	return raw, s.history[raw]
}

func TestConversationTopicProgressEvidenceAndBounds(t *testing.T) {
	idx := testSourceIndex{history: map[string]bool{"item-1": true}, references: map[string]string{"m1": "item-1"}}
	row := db.AssistantConversationTopicRow{LogicalConversationID: "chat", ID: "topic-a", Title: "Release date", Status: "needs_action", SourceItemID: "item-1"}
	progress, err := FromModel(row, assistantwire.ConversationTopicModelTopic{Changed: "Friday was selected.", Why: "The owner confirmed it.", Next: "Update the invitation.", EvidenceItemIDs: []assistantwire.ConversationItemID{"m1"}}, idx, idx.history)
	if err != nil || len(progress.EvidenceItemIDs) != 1 || progress.EvidenceItemIDs[0] != "item-1" || progress.Next != "Update the invitation." {
		t.Fatalf("valid evidence did not canonicalize: %+v, %v", progress, err)
	}
	for _, candidate := range []assistantwire.ConversationTopicModelTopic{
		{Changed: "Unsupported", EvidenceItemIDs: []assistantwire.ConversationItemID{"missing"}},
		{Changed: "No cited evidence"},
		{Changed: "Too much evidence", EvidenceItemIDs: []assistantwire.ConversationItemID{"m1", "m1", "m1", "m1", "m1", "m1", "m1"}},
	} {
		if got, err := FromModel(row, candidate, idx, idx.history); err == nil || got != nil {
			t.Fatalf("invalid progress was accepted: %+v, %v", got, err)
		}
	}
	bounded, err := FromModel(row, assistantwire.ConversationTopicModelTopic{Changed: strings.Repeat("界", 400), Why: strings.Repeat("界", 500), Next: strings.Repeat("界", 400), EvidenceItemIDs: []assistantwire.ConversationItemID{"item-1"}}, idx, idx.history)
	if err != nil || utf8.RuneCountInString(bounded.Changed) != assistantwire.ConversationTopicProgressChangedMax || utf8.RuneCountInString(bounded.Why) != assistantwire.ConversationTopicProgressWhyMax || utf8.RuneCountInString(bounded.Next) != assistantwire.ConversationTopicProgressNextMax {
		t.Fatalf("bounded fields = %+v, %v", bounded, err)
	}
	linked := row
	linked.TodoID = "todo-1"
	linkedProgress, err := FromModel(linked, assistantwire.ConversationTopicModelTopic{Next: "Model-invented next"}, idx, idx.history)
	if err != nil || linkedProgress.Next != "" {
		t.Fatalf("linked model next action survived: %+v, %v", linkedProgress, err)
	}
}

func TestConversationTopicFingerprintIsSemantic(t *testing.T) {
	at := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	board := db.AssistantConversationTopicBoardRow{Version: 1, History: "h1", Epoch: 2, ProjectionVersion: 3, UpdatedAt: at}
	p := assistantwire.ConversationTopicProgress{
		Title: "Original wording", Status: assistantwire.ConversationTopicHandedOff, Resolution: "Original resolution",
		Changed: "Original delta", Why: "Original reason", Next: "Ignored linked suggestion",
		SourceItemID: "item-1", EvidenceItemIDs: []assistantwire.ConversationItemID{"item-2", "item-1"}, TodoID: wireids.TodoID("todo-1"),
		NextAction: &assistantwire.TodoJourneyNextAction{Action: assistantwire.TodoJourneyActionReviewWait, Reason: assistantwire.TodoJourneyReasonWaiting,
			Target: assistantwire.TodoJourneyTargetWait, Since: at, AgeSeconds: 10,
			Wait: &assistantwire.TodoJourneyWaitDetails{Reason: "Waiting for review", Target: "reviewer", WakeAt: at.Add(time.Hour)}},
		Blockers:   []assistantwire.ConversationTopicProgressBlocker{{ID: "b1", Kind: "manual_wait", TargetRef: "review"}},
		Milestones: []assistantwire.ConversationTopicProgressMilestone{{Code: assistantwire.TodoJourneyEventReviewAccepted, At: at, Ref: "review-1"}},
	}
	first := Fingerprint(board, p, nil)
	rephrased := p
	rephrased.Title, rephrased.Resolution, rephrased.Changed, rephrased.Why = "New wording", "New resolution", "New prose", "New reason"
	rephrased.EvidenceItemIDs = []assistantwire.ConversationItemID{"item-1", "item-2"}
	next := *p.NextAction
	next.Since, next.AgeSeconds = at.Add(time.Minute), 999
	wait := *p.NextAction.Wait
	wait.WakeAt, wait.Until = at.Add(2*time.Hour), at.Add(2*time.Hour)
	next.Wait = &wait
	rephrased.NextAction = &next
	board.Version, board.UpdatedAt = 9, at.Add(time.Hour)
	if got := Fingerprint(board, rephrased, nil); got != first {
		t.Fatalf("prose/order/display time changed semantic fingerprint: %s != %s", got, first)
	}
	for name, mutate := range map[string]func(*assistantwire.ConversationTopicProgress){
		"status": func(p *assistantwire.ConversationTopicProgress) { p.Status = assistantwire.ConversationTopicResolved },
		"evidence": func(p *assistantwire.ConversationTopicProgress) {
			p.EvidenceItemIDs = []assistantwire.ConversationItemID{"item-1"}
		},
		"next": func(p *assistantwire.ConversationTopicProgress) {
			p.NextAction.Reason = assistantwire.TodoJourneyReasonParked
		},
		"blocker": func(p *assistantwire.ConversationTopicProgress) { p.Blockers[0].TargetRef = "different wait" },
		"milestone": func(p *assistantwire.ConversationTopicProgress) {
			p.Milestones[0].Code = assistantwire.TodoJourneyEventReviewRework
		},
		"reopen": func(p *assistantwire.ConversationTopicProgress) { p.ReopenGeneration = at.Format(time.RFC3339Nano) },
	} {
		t.Run(name, func(t *testing.T) {
			changed := p
			baseNext := *p.NextAction
			baseWait := *p.NextAction.Wait
			baseNext.Wait = &baseWait
			changed.NextAction = &baseNext
			changed.Blockers = append([]assistantwire.ConversationTopicProgressBlocker(nil), p.Blockers...)
			changed.Milestones = append([]assistantwire.ConversationTopicProgressMilestone(nil), p.Milestones...)
			mutate(&changed)
			if got := Fingerprint(board, changed, nil); got == first {
				t.Fatal("semantic change did not change fingerprint")
			}
		})
	}
}
