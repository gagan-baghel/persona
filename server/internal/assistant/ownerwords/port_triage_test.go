package ownerwords_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/progresstest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The owner's correction is stored in the core's form, moves the line to the task it names (or off any task), and is
// never overwritten by a triage; what the core refuses is invalid, an unknown line missing.
func TestThePortRecordsTheOwnersCorrections(t *testing.T) {
	st := &ownerwordstest.Store{}
	host := progresstest.New(platformtest.NewBase(t), st)
	port := ownerwords.NewPort(host, host)
	ctx := context.Background()
	id := st.Put(db.OwnerUtteranceRow{At: time.Now().UTC(), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
		SessionID: "chat-1", ItemID: "item-1", Text: "Book the hotel.", Source: db.UtteranceSourceOwnerApp})
	line := modapi.OwnerUtteranceID(strconv.FormatInt(id, 10))
	if err := port.CorrectOwnerUtterance(ctx, modapi.OwnerUtteranceCorrection{ID: line, Verdict: modapi.OwnerUtteranceVerdictTask,
		Task: "todo_trip"}); err != nil {
		t.Fatal(err)
	}
	if r := st.Rows()[0]; r.Corrected != "task:todo_trip" || r.CorrectedAt.IsZero() {
		t.Errorf("corrected %q at %v", r.Corrected, r.CorrectedAt)
	}
	if l := st.Links()[id]; l.TaskID != "todo_trip" || l.By != db.TaskWordsByOwner {
		t.Errorf("link = %+v, want the owner's, on todo_trip", l)
	}
	words, err := port.TaskOwnerUtterances(ctx, "todo_trip")
	if err != nil || len(words) != 1 || words[0].Text != "Book the hotel." || words[0].Correction != modapi.OwnerUtteranceVerdictTask {
		t.Errorf("the task's words: %+v, %v", words, err)
	}
	if err := port.SortOwnerUtterance(ctx, modapi.OwnerUtteranceSort{ID: line, Verdict: modapi.OwnerUtteranceVerdictNotTask,
		Reason: "chat", Model: "m", PromptVersion: 1}); !errors.Is(err, modapi.ErrOwnerUtteranceCorrected) {
		t.Errorf("a triage over the correction: %v", err)
	}
	if err := port.CorrectOwnerUtterance(ctx, modapi.OwnerUtteranceCorrection{ID: line, Verdict: modapi.OwnerUtteranceVerdictNotTask}); err != nil {
		t.Fatal(err)
	}
	if _, linked := st.Links()[id]; linked || st.Rows()[0].Corrected != "not_task" {
		t.Errorf("not a task left the line linked or uncorrected: %+v", st.Rows()[0])
	}
	for name, c := range map[string]modapi.OwnerUtteranceCorrection{
		"unsure is no correction":  {ID: line, Verdict: modapi.OwnerUtteranceVerdictUnsure},
		"a task without its id":    {ID: line, Verdict: modapi.OwnerUtteranceVerdictTask},
		"not a task naming a task": {ID: line, Verdict: modapi.OwnerUtteranceVerdictNotTask, Task: "todo_trip"},
		"not an utterance id":      {ID: "x", Verdict: modapi.OwnerUtteranceVerdictNotTask},
	} {
		if err := port.CorrectOwnerUtterance(ctx, c); !errors.Is(err, modapi.ErrOwnerUtteranceInvalid) {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}
	if err := port.CorrectOwnerUtterance(ctx, modapi.OwnerUtteranceCorrection{ID: "999", Verdict: modapi.OwnerUtteranceVerdictNotTask}); !errors.Is(err, modapi.ErrOwnerUtteranceMissing) {
		t.Errorf("an unknown line: %v, want missing", err)
	}
}

// A task the triage opened is new until the owner has seen it; seeing another task changes nothing.
func TestSeeingATaskTheTriageOpened(t *testing.T) {
	st := &ownerwordstest.Store{}
	host := progresstest.New(platformtest.NewBase(t), st)
	port := ownerwords.NewPort(host, host)
	id := st.Put(db.OwnerUtteranceRow{At: time.Now().UTC(), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
		SessionID: "chat-1", ItemID: "item-1", Text: "Plan the trip.", Source: db.UtteranceSourceOwnerApp})
	now := time.Now().UTC()
	if err := st.SortOwnerUtteranceInto(context.Background(), db.OwnerUtteranceSorting{
		Triage: db.OwnerUtteranceTriage{ID: id, State: db.UtteranceStateSorted, Triage: "new:todo_trip", Reason: "new",
			Model: "m", PromptVersion: 1, At: now},
		Link:   &db.TaskWordsLink{UtteranceID: id, TaskID: "todo_trip", By: db.TaskWordsByTriage, Opened: true, At: now},
		Opened: &db.TaskWordsOpened{TaskID: "todo_trip", At: now}}); err != nil {
		t.Fatal(err)
	}
	for _, task := range []assistantwire.TaskID{"todo_other", "todo_trip"} {
		if err := port.SeeOwnerWordsTask(context.Background(), task); err != nil {
			t.Fatal(err)
		}
	}
	if seen, ok := st.Opened()["todo_trip"]; !ok || !seen || len(st.Opened()) != 1 {
		t.Errorf("opened = %v, want todo_trip seen", st.Opened())
	}
}

// The queue's port without a triage (Words.Port) has none to run: its loop and its rounds answer unavailable.
func TestAPortWithoutTheTriage(t *testing.T) {
	w, _ := queue(t)
	if err := w.Port().RunOwnerUtteranceTriage(context.Background()); !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
		t.Errorf("Run: %v", err)
	}
	if _, err := w.Port().TriageOwnerUtterances(context.Background()); !errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable) {
		t.Errorf("Now: %v", err)
	}
}

// AgentInput keeps what source.OwnerInput keeps, with the send's client message id, at the hub's time or now.
func TestAgentInput(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.FixedZone("x", 3600))
	detail, when, ok := ownerwords.AgentInput("Please check the build.", assistantwire.OwnerInputApp, "cm-1", at)
	if !ok || !when.Equal(at) || when.Location() != time.UTC || ownerwords.OwnerInputClientMsgID(detail) != "cm-1" {
		t.Errorf("kept %v at %v (%v), detail %v", ok, when, when.Location(), detail)
	}
	if _, when, ok := ownerwords.AgentInput("Please check the build.", assistantwire.OwnerInputApp, "", time.Time{}); !ok || time.Since(when) > time.Minute {
		t.Errorf("no time: %v %v, want now", ok, when)
	}
	if _, _, ok := ownerwords.AgentInput("/compact", assistantwire.OwnerInputApp, "", at); ok {
		t.Error("a command was kept")
	}
}
