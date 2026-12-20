package records

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// fakeHost is the record tools' Host in their tests: the platform's fake, one task (task-1, open unless closed says
// otherwise), the owner's answer to a change (refused: not allowed, with what the conversation is told), whether the
// call comes from a conversation that writes to other people, whether the store keeps decisions, and the writes the
// tools asked for, in order.
type fakeHost struct {
	*platformtest.FakeBase
	closed     bool
	refused    bool
	outward    bool
	noDecision bool
	gates      []assistantwire.TaskGateRecord
	links      []assistantwire.TaskLinkRecord
	decisions  []db.TodoDecisionRow
	asked      []string // the tools the owner was asked to allow
	writes     []string
}

var errNoTask = errors.New("no such task")

func (h *fakeHost) ToolTask(_ context.Context, id assistantwire.TaskID) (string, string, bool, error) {
	if strings.TrimSpace(string(id)) != "task-1" {
		return "", "", false, errNoTask
	}
	return "task-1", "Fix the login crash", h.closed, nil
}

func (h *fakeHost) ConfirmToolWrite(_ context.Context, machine, self, tool, title string, args json.RawMessage) (string, bool, error) {
	h.asked = append(h.asked, tool+" "+machine+"/"+self+" "+title)
	if h.refused {
		return "nothing changed", false, nil
	}
	return "", true, nil
}

func (h *fakeHost) OutwardCall(context.Context) bool { return h.outward }

func (h *fakeHost) TaskGates(_ context.Context, id string) ([]assistantwire.TaskGateRecord, error) {
	return h.gates, nil
}

func (h *fakeHost) AddTaskGate(_ context.Context, id string, in assistantwire.TaskGateInput) (assistantwire.TaskGateRecord, error) {
	h.writes = append(h.writes, "add gate "+id+" "+string(in.Kind)+" "+in.Target)
	return assistantwire.TaskGateRecord{ID: "gate-9", Kind: in.Kind, Target: in.Target}, nil
}

func (h *fakeHost) FinishTaskGate(_ context.Context, id, blocker string, satisfied bool) error {
	verb := "remove"
	if satisfied {
		verb = "satisfy"
	}
	h.writes = append(h.writes, verb+" gate "+id+" "+blocker)
	return nil
}

func (h *fakeHost) TaskLinks(context.Context, string) ([]assistantwire.TaskLinkRecord, error) {
	return h.links, nil
}

func (h *fakeHost) SaveTaskLink(_ context.Context, id string, in assistantwire.TaskLinkInput, create bool) (assistantwire.TaskLinkRecord, error) {
	verb := "update"
	if create {
		verb = "add"
	}
	h.writes = append(h.writes, verb+" link "+id+" "+in.URL)
	return assistantwire.TaskLinkRecord{ID: "link-1", URL: in.URL}, nil
}

func (h *fakeHost) DeleteTaskLink(_ context.Context, taskID, linkID string) error {
	h.writes = append(h.writes, "remove link "+taskID+" "+linkID)
	return nil
}

func (h *fakeHost) DecisionStoreMissing() error {
	if h.noDecision {
		return errors.New("decisions need the hub's database")
	}
	return nil
}

func (h *fakeHost) TaskDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error) {
	return h.decisions, nil
}

func (h *fakeHost) NewTaskDecision(id, question, choice, reason, machine, self string) db.TodoDecisionRow {
	return db.TodoDecisionRow{ID: "dec_1", TodoID: id, Question: strings.TrimSpace(question), Choice: strings.TrimSpace(choice),
		Reason: strings.TrimSpace(reason), Source: db.DecisionOutcome, SourceMachine: machine, SourceSession: self}
}

func (h *fakeHost) SaveTaskDecision(_ context.Context, row db.TodoDecisionRow) (bool, error) {
	h.writes = append(h.writes, "record decision "+row.TodoID+" "+row.Question+" "+row.Choice)
	return true, nil
}

func (h *fakeHost) PutTaskExternalRun(_ context.Context, id string, run assistantwire.TodoExternalRun, mode string) (assistantwire.TaskWritten, bool, error) {
	h.writes = append(h.writes, mode+" run "+id+" "+run.Source+"/"+string(run.RunID))
	return assistantwire.TaskWritten{ID: assistantwire.TaskID(id)}, true, nil
}

func (h *fakeHost) ClearTaskExternalRun(_ context.Context, id string) (assistantwire.TaskWritten, bool, error) {
	h.writes = append(h.writes, "unlink run "+id)
	return assistantwire.TaskWritten{ID: assistantwire.TaskID(id)}, false, nil
}

func newFake(t *testing.T) (*Component, *fakeHost) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	return New(h), h
}

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package").
func TestNewTakesNoService(t *testing.T) {
	c, _ := newFake(t)
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
}

type toolFunc func(c *Component, ctx context.Context, machine, self string, args json.RawMessage) (string, error)

func run(t *testing.T, c *Component, tool toolFunc, args string) (string, error) {
	t.Helper()
	return tool(c, t.Context(), "m1", "s1", json.RawMessage(args))
}

// The tools read their arguments strictly and name the task first: an unknown field or an unknown task changes nothing
// and asks the owner nothing.
func TestRecordToolsRefuseBadArgumentsAndUnknownTasks(t *testing.T) {
	for name, tool := range map[string]toolFunc{
		"task_gates": (*Component).GatesTool, "task_links": (*Component).LinksTool,
		"task_decisions": (*Component).DecisionsTool, "task_external_run": (*Component).ExternalRunTool,
	} {
		t.Run(name, func(t *testing.T) {
			c, h := newFake(t)
			if _, err := run(t, c, tool, `{"id":"task-1","action":"list","bogus":1}`); err == nil || !strings.HasPrefix(err.Error(), "arguments: ") || !strings.Contains(err.Error(), "\nparams: ") {
				t.Fatalf("an unknown field: err = %v", err)
			}
			action := `"list"`
			if name == "task_external_run" {
				action = `"unlink"`
			}
			if _, err := run(t, c, tool, `{"id":"task-2","action":`+action+`}`); !errors.Is(err, errNoTask) {
				t.Fatalf("an unknown task: err = %v", err)
			}
			if len(h.asked) != 0 || len(h.writes) != 0 {
				t.Fatalf("asked %v, wrote %v", h.asked, h.writes)
			}
		})
	}
}

func TestGatesToolListsAndChangesGatesOnceAllowed(t *testing.T) {
	c, h := newFake(t)
	h.gates = []assistantwire.TaskGateRecord{{ID: "gate-1", Target: "task-0"}}
	out, err := run(t, c, (*Component).GatesTool, `{"id":" task-1 ","action":"list"}`)
	var listed assistantwire.TaskGatesReply
	if err != nil || json.Unmarshal([]byte(out), &listed) != nil || len(listed.Gates) != 1 || listed.Gates[0].ID != "gate-1" {
		t.Fatalf("list = %s, %v", out, err)
	}
	if len(h.asked) != 0 {
		t.Fatalf("a list asked the owner: %v", h.asked)
	}

	out, err = run(t, c, (*Component).GatesTool, `{"id":"task-1","action":"add","kind":"todo_done","target":"task-0"}`)
	if err != nil || !strings.Contains(out, `"gate":{"id":"gate-9","kind":"todo_done","target":"task-0"`) {
		t.Fatalf("add = %s, %v", out, err)
	}
	for _, action := range []string{"remove", "satisfy"} {
		if out, err := run(t, c, (*Component).GatesTool, `{"id":"task-1","action":"`+action+`","gate_id":" gate-1 "}`); err != nil || out != `{"ok":true}` {
			t.Fatalf("%s = %s, %v", action, out, err)
		}
	}
	want := []string{"add gate task-1 todo_done task-0", "remove gate task-1 gate-1", "satisfy gate task-1 gate-1"}
	if !slices.Equal(h.writes, want) {
		t.Fatalf("writes = %q, want %q", h.writes, want)
	}
	if len(h.asked) != 3 || h.asked[0] != "task_gates m1/s1 Fix the login crash" {
		t.Fatalf("asked = %q", h.asked)
	}
}

// What the tool can refuse by itself it refuses before it asks the owner; what the owner does not allow is not written.
func TestGatesToolRefusesBeforeAskingAndWritesNothingNotAllowed(t *testing.T) {
	c, h := newFake(t)
	for args, want := range map[string]string{
		`{"id":"task-1","action":"remove"}`:                     "gate_id is required",
		`{"id":"task-1","action":"satisfy","gate_id":"  "}`:     "gate_id is required",
		`{"id":"task-1","action":"close"}`:                      "action must be list, add, remove or satisfy",
		`{"id":"task-1","action":"add","kind":"todo_done"}`:     "",
		`{"id":"task-1","action":"remove","gate_id":"gate-1"}`:  "",
		`{"id":"task-1","action":"satisfy","gate_id":"gate-1"}`: "",
	} {
		h.closed, h.refused, h.asked = false, true, nil
		out, err := run(t, c, (*Component).GatesTool, args)
		switch {
		case want != "" && (err == nil || err.Error() != want || len(h.asked) != 0):
			t.Errorf("%s: err = %v, asked %v; want %q before asking", args, err, h.asked, want)
		case want == "" && (err != nil || out != "nothing changed" || len(h.asked) != 1):
			t.Errorf("%s: = %q, %v, asked %v; want the refusal", args, out, err, h.asked)
		}
	}
	h.closed, h.refused, h.asked = true, false, nil
	if _, err := run(t, c, (*Component).GatesTool, `{"id":"task-1","action":"add","kind":"todo_done"}`); !errors.Is(err, db.ErrTodoCompleted) || len(h.asked) != 0 {
		t.Fatalf("add to a closed task: err = %v, asked %v", err, h.asked)
	}
	if out, err := run(t, c, (*Component).GatesTool, `{"id":"task-1","action":"remove","gate_id":"gate-1"}`); err != nil || out != `{"ok":true}` {
		t.Fatalf("remove from a closed task = %s, %v", out, err)
	}
	if want := []string{"remove gate task-1 gate-1"}; !slices.Equal(h.writes, want) {
		t.Fatalf("writes = %q, want %q", h.writes, want)
	}
}

func TestLinksToolKeepsLinksFromOutwardConversations(t *testing.T) {
	c, h := newFake(t)
	h.links = []assistantwire.TaskLinkRecord{{ID: "link-0", URL: "https://example.com/a"}}
	if out, err := run(t, c, (*Component).LinksTool, `{"id":"task-1","action":"list"}`); err != nil || !strings.Contains(out, `"url":"https://example.com/a"`) {
		t.Fatalf("list = %s, %v", out, err)
	}
	h.outward = true
	if out, err := run(t, c, (*Component).LinksTool, `{"id":"task-1","action":"list"}`); err == nil || out != "" {
		t.Fatalf("an outward conversation's list = %s, %v", out, err)
	}
	for _, args := range []string{
		`{"id":"task-1","action":"add","link":{"url":"https://example.com/b"}}`,
		`{"id":"task-1","action":"update","link":{"id":"link-0","url":"https://example.com/c"}}`,
		`{"id":"task-1","action":"remove","link":{"id":"link-0"}}`,
	} {
		if _, err := run(t, c, (*Component).LinksTool, args); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
	}
	want := []string{"add link task-1 https://example.com/b", "update link task-1 https://example.com/c", "remove link task-1 link-0"}
	if !slices.Equal(h.writes, want) {
		t.Fatalf("writes = %q, want %q", h.writes, want)
	}
	h.writes, h.asked, h.refused = nil, nil, true
	if out, err := run(t, c, (*Component).LinksTool, `{"id":"task-1","action":"remove","link":{"id":"link-0"}}`); err != nil || out != "nothing changed" || len(h.writes) != 0 {
		t.Fatalf("a refused remove = %q, %v, wrote %v", out, err, h.writes)
	}
	if _, err := run(t, c, (*Component).LinksTool, `{"id":"task-1","action":"move"}`); err == nil || err.Error() != "action must be list, add, update or remove" {
		t.Fatalf("an unknown action: %v", err)
	}
	if len(h.asked) != 1 {
		t.Fatalf("asked = %q", h.asked)
	}
}

func TestDecisionsToolNeedsTheStoreAndAQuestionAndChoice(t *testing.T) {
	c, h := newFake(t)
	if out, err := run(t, c, (*Component).DecisionsTool, `{"id":"task-1","action":"list"}`); err != nil || out != `{"decisions":[]}` {
		t.Fatalf("no decisions = %s, %v", out, err)
	}
	if _, err := run(t, c, (*Component).DecisionsTool, `{"id":"task-1","action":"record","question":" ","choice":"yes"}`); err == nil ||
		err.Error() != "question and choice are required to record an outcome" || len(h.asked) != 0 {
		t.Fatalf("an empty question: %v, asked %v", err, h.asked)
	}
	out, err := run(t, c, (*Component).DecisionsTool, `{"id":"task-1","action":"record","question":"Ship it?","choice":" yes ","reason":"green"}`)
	if err != nil || !strings.Contains(out, `"inserted":true`) || !strings.Contains(out, `"choice":"yes"`) {
		t.Fatalf("record = %s, %v", out, err)
	}
	if want := []string{"record decision task-1 Ship it? yes"}; !slices.Equal(h.writes, want) || len(h.asked) != 1 {
		t.Fatalf("writes = %q, asked %q", h.writes, h.asked)
	}
	h.noDecision = true
	for _, action := range []string{"list", "record", "forget"} {
		if _, err := run(t, c, (*Component).DecisionsTool, `{"id":"task-1","action":"`+action+`","question":"q","choice":"c"}`); err == nil ||
			err.Error() != "decisions need the hub's database" {
			t.Fatalf("%s without the store: %v", action, err)
		}
	}
	if len(h.asked) != 1 || len(h.writes) != 1 {
		t.Fatalf("without the store: asked %q, wrote %q", h.asked, h.writes)
	}
}

func TestExternalRunToolLinksUpdatesAndUnlinks(t *testing.T) {
	c, h := newFake(t)
	if _, err := run(t, c, (*Component).ExternalRunTool, `{"id":"task-2","action":"upsert"}`); err == nil ||
		err.Error() != "action must be link, update or unlink" {
		t.Fatalf("an unknown action is refused before the task is read: %v", err)
	}
	for _, action := range []string{"link", "update"} {
		out, err := run(t, c, (*Component).ExternalRunTool, `{"id":"task-1","action":"`+action+`","run":{"source":"ci","run_id":"r1","status":"running","updated_at":"2026-01-02T03:04:05Z"}}`)
		if err != nil || !strings.Contains(out, `"changed":true`) || !strings.Contains(out, `"id":"task-1"`) {
			t.Fatalf("%s = %s, %v", action, out, err)
		}
	}
	if out, err := run(t, c, (*Component).ExternalRunTool, `{"id":"task-1","action":"unlink"}`); err != nil || !strings.Contains(out, `"changed":false`) {
		t.Fatalf("unlink = %s, %v", out, err)
	}
	want := []string{"link run task-1 ci/r1", "update run task-1 ci/r1", "unlink run task-1"}
	if !slices.Equal(h.writes, want) || len(h.asked) != 3 || h.asked[2] != "task_external_run m1/s1 Fix the login crash" {
		t.Fatalf("writes = %q, asked %q", h.writes, h.asked)
	}
	h.refused, h.writes = true, nil
	if out, err := run(t, c, (*Component).ExternalRunTool, `{"id":"task-1","action":"unlink"}`); err != nil || out != "nothing changed" || len(h.writes) != 0 {
		t.Fatalf("a refused unlink = %q, %v, wrote %v", out, err, h.writes)
	}
}
