package tododir

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestWaitingArgs(t *testing.T) {
	if k, err := WaitingKind(" external "); err != nil || k != db.WaitingKindExternal {
		t.Fatalf("WaitingKind = %q, %v", k, err)
	}
	if _, err := WaitingKind("deploy"); !errors.Is(err, db.ErrInvalidTodoWaitingKind) {
		t.Fatalf("an unknown kind: %v", err)
	}
	if k, on, err := WaitingPlan("external", " the deploy "); err != nil || *k != db.WaitingKindExternal || *on != "the deploy" {
		t.Fatalf("WaitingPlan = %v %v %v", k, on, err)
	}
	if k, on, err := WaitingPlan("", ""); err != nil || k != nil || on != nil {
		t.Fatalf("no wait = %v %v %v", k, on, err)
	}
	if _, _, err := WaitingPlan("", "the deploy"); !errors.Is(err, db.ErrTodoWaitingOnRequiresKind) {
		t.Fatalf("waiting_on alone: %v", err)
	}

	deploy := " the deploy "
	if e, err := ExternalWait(&deploy); err != nil || *e.WaitingKind != db.WaitingKindExternal || *e.WaitingOn != "the deploy" {
		t.Fatalf("ExternalWait = %+v, %v", e, err)
	}
	empty := " "
	if e, err := ExternalWait(&empty); err != nil || *e.WaitingKind != "" || *e.WaitingOn != "" {
		t.Fatalf("an empty waiting_on clears: %+v, %v", e, err)
	}
	if e, err := ExternalWait(nil); err != nil || e.WaitingKind != nil || e.WaitingOn != nil {
		t.Fatalf("no waiting_on changes nothing: %+v, %v", e, err)
	}
	long := strings.Repeat("x", db.MaxTodoWaitingOnLen+1)
	if _, err := ExternalWait(&long); !errors.Is(err, db.ErrTodoWaitingOnTooLong) {
		t.Fatalf("an overlong waiting_on: %v", err)
	}
}

// The to-do tools name what they did not save instead of dropping it: a model's made-up "status" is reported back, the
// fields the tool reads (its own, an embedded struct's, any letter case) are not.
func TestUnknownArgsAndReceipts(t *testing.T) {
	type target struct {
		ID string `json:"id"`
	}
	var read struct {
		target
		Title     string          `json:"title"`
		WaitingOn *string         `json:"waiting_on,omitempty"`
		Raw       json.RawMessage `json:"raw"`
		Skipped   string          `json:"-"`
		unread    string
	}
	_ = read.unread
	args := json.RawMessage(`{"id":"todo_1","Title":"Release check","waiting_on":"the deploy","raw":null,"status":"waiting for the deploy","Skipped":"x","state":"x"}`)
	if got := UnknownArgs(args, read); !slices.Equal(got, []string{"Skipped", "state", "status"}) {
		t.Fatalf("UnknownArgs = %v", got)
	}
	if got := UnknownArgs(json.RawMessage(`{"id":"todo_1"}`), &read); got != nil {
		t.Fatalf("every argument read: %v", got)
	}
	if got := UnknownArgs(json.RawMessage(`["x"]`), read); got != nil {
		t.Fatalf("not an object: %v", got)
	}

	if got := SavedReceipt("Waiting · the deploy", nil); got != "\nStatus the owner sees: Waiting · the deploy" {
		t.Fatalf("receipt = %q", got)
	}
	if got := SavedReceipt(StatusUnavailable, nil); got != "\nStatus the owner sees: unavailable" {
		t.Fatalf("unavailable receipt = %q", got)
	}
	if got := SavedReceipt("Not started", []string{"status"}); got != "\nStatus the owner sees: Not started\nNot saved (this tool has no such field): status." {
		t.Fatalf("receipt with an unknown argument = %q", got)
	}
	if got := SavedReceipt("", nil); got != "" {
		t.Fatalf("nothing to say = %q", got)
	}
	if got := NotSaved([]string{"state", "status"}); got != "Not saved (this tool has no such field): state, status. " {
		t.Fatalf("NotSaved = %q", got)
	}

	reply, err := TaskReply(assistantwire.TaskWriteReply{Task: assistantwire.TaskWritten{ID: "todo_1", Title: "Release check"}}, "Waiting · the deploy")
	var got struct {
		Task   assistantwire.TaskWritten `json:"task"`
		Status string                    `json:"status"`
	}
	if err != nil || json.Unmarshal([]byte(reply), &got) != nil || got.Task.ID != "todo_1" || got.Status != "Waiting · the deploy" {
		t.Fatalf("TaskReply = %s (%v)", reply, err)
	}
	replyUnavailable, err := TaskReply(assistantwire.TaskWriteReply{Task: assistantwire.TaskWritten{ID: "todo_1", Title: "Release check"}}, StatusUnavailable)
	if err != nil || !strings.Contains(replyUnavailable, `"status":"unavailable"`) {
		t.Fatalf("unavailable TaskReply = %s (%v)", replyUnavailable, err)
	}
}
