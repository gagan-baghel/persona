package schedule

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// autonomyTestHost is the Host a consent decision needs here: the platform's base (the hello the switch is read from,
// the log the audit line goes to) and the models component (the launcher kinds a paid API turn is read from).
type autonomyTestHost struct {
	Host
	base   *platformtest.FakeBase
	models *models.Component
	items  []proto.Item
}

func (h *autonomyTestHost) Hello(ctx context.Context) assistantwire.Hello { return h.base.Hello(ctx) }
func (h *autonomyTestHost) Logf(format string, args ...any)               { h.base.Logf(format, args...) }
func (h *autonomyTestHost) Models() *models.Component                     { return h.models }

// The unattended marks a plain conversation does not carry (recurringCallUnattended reads them all).
func (h *autonomyTestHost) ActiveExternalWatchWake(string, string, time.Time) (assistantwire.ExternalWatchID, bool) {
	return "", false
}
func (h *autonomyTestHost) HandedOver(string) bool   { return false }
func (h *autonomyTestHost) IsInboxAgent(string) bool { return false }
func (h *autonomyTestHost) IsInboxModelCall(context.Context, string, string, string) bool {
	return false
}
func (h *autonomyTestHost) IsGuest(context.Context, string, string) bool { return false }
func (h *autonomyTestHost) LastTurnItems(context.Context, string, string) ([]proto.Item, bool) {
	return h.items, true
}
func (h *autonomyTestHost) Call(_ context.Context, _, method string, _ any, out any) error {
	if method == assistantwire.DeviceSessionItems && out != nil {
		raw, err := json.Marshal(map[string]any{"items": h.items})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return nil
}

// modelsTestHost is the models component's Host here: the platform's base (its store is what the launcher list is
// read from). Nothing else of it is reached by the code under test.
type modelsTestHost struct {
	models.Host
	base *platformtest.FakeBase
}

func (h *modelsTestHost) Store() platform.Store { return h.base.Store() }

func newAutonomyHost(t *testing.T, internalFleetAutonomy bool) *autonomyTestHost {
	t.Helper()
	b := platformtest.NewBase(t)
	b.SetHello(assistantwire.Hello{Assistant: assistantwire.Placement{InternalFleetAutonomy: internalFleetAutonomy}})
	return &autonomyTestHost{
		base:   b,
		models: models.New(&modelsTestHost{base: b}),
		items:  []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Please set up this check"}},
	}
}

func TestIsUnattendedAfterRestart(t *testing.T) {
	for _, kind := range []string{proto.SourcePatrol, proto.SourceFollowup} {
		t.Run(kind, func(t *testing.T) {
			h := newAutonomyHost(t, true)
			h.items = []proto.Item{
				{Role: "user", Kind: proto.KindText, Text: "Update dependencies", Source: &proto.MessageSource{Kind: kind}},
				{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mcp__persona__task_plan"},
			}
			c := New(h) // Only the conversation survived the restart.
			if !c.IsUnattended(t.Context(), "box", "chat-1") {
				t.Fatal("a scheduled turn became attended when the hub forgot the round")
			}
			h.items = append(h.items, proto.Item{Role: "user", Kind: proto.KindText, Text: "Also update the linter", ClientMsgID: "m-1"})
			if c.IsUnattended(t.Context(), "box", "chat-1") {
				t.Fatal("the owner's next turn inherited the scheduled turn's restrictions")
			}
		})
	}
}

func interview() Task {
	t := internalTask()
	t.Space = "work-space"
	return t
}

func pushing() Task {
	t := internalTask()
	t.Push = PushEvery
	return t
}

func withInbox() Task {
	t := internalTask()
	t.Inbox = InboxWorthy
	return t
}

func withRunIf() Task {
	t := internalTask()
	t.RunIf = &RoutineCheck{Command: "test -f /tmp/x"}
	return t
}

func withWakeOn() Task {
	t := internalTask()
	t.WakeOn = &TaskWakeOn{Source: "larkcli", Chat: "oc_9", Direct: true}
	return t
}

func onAnotherMachine() Task {
	t := internalTask()
	t.ExecutionMachineID = "other-box"
	return t
}

// internalTask is the task shape the bypass exists for: a check or patrol of the owner's own conversation, asking
// rather than pushing, with nothing that leaves it.
func internalTask() Task {
	return Task{ID: "rt_patrol", Title: "巡检", Prompt: "看看部署", Repeat: RepeatInterval, EveryMinutes: 60,
		Enabled: true, Push: PushAsked, SessionID: "chat-1", MachineID: "box"}
}

// TestInternalScheduleMaySkipCard is the whole matrix of the switch: only a pure internal candidate the owner asked
// for, in an attended conversation, with the switch on, goes without the second card; every other axis keeps it.
func TestInternalScheduleMaySkipCard(t *testing.T) {
	for _, tc := range []struct {
		name   string
		on     bool
		req    recurringConsentRequest
		attend func(*Component)
		want   bool
	}{
		{name: "owner asked, switch on, pure internal", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: internalTask(), MachineID: "box", SessionID: "chat-1"}, want: true},
		{name: "switch off", on: false, req: recurringConsentRequest{
			UserRequested: true, Candidate: internalTask(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "model guessed it", on: true, req: recurringConsentRequest{
			Candidate: internalTask(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "a space of its own", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: interview(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "pushes every run", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: pushing(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "an inbox row", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: withInbox(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "a run_if command", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: withRunIf(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "a new run_if on a create", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: internalTask(), NewRunIf: &RoutineCheck{Command: "true"},
			MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "a wake-on", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: withWakeOn(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "a second computer", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: onAnotherMachine(), MachineID: "box", SessionID: "chat-1"}, want: false},
		{name: "an unattended conversation", on: true, req: recurringConsentRequest{
			UserRequested: true, Candidate: internalTask(), MachineID: "box", SessionID: "chat-1"},
			// A clean-round session is the part of "unattended" that is the component's own book.
			attend: func(c *Component) {
				c.sched.Mu.Lock()
				defer c.sched.Mu.Unlock()
				if c.sched.Clean == nil {
					c.sched.Clean = map[string]string{}
				}
				c.sched.Clean["chat-1"] = "clean"
			}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(newAutonomyHost(t, tc.on))
			if tc.attend != nil {
				tc.attend(c)
			}
			if got := c.internalScheduleMaySkipCard(t.Context(), tc.req); got != tc.want {
				t.Fatalf("internalScheduleMaySkipCard = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestInternalScheduleEditKeepsACardedTaskCared: an edit may not turn a task that needed the owner's card into a
// cardless one, so both the candidate and the previous task must be pure internal.
func TestInternalScheduleEditKeepsACardedTaskCared(t *testing.T) {
	c := New(newAutonomyHost(t, true))
	previous := pushing()
	req := recurringConsentRequest{UserRequested: true, Action: recurringConsentEdit,
		Candidate: internalTask(), Previous: &previous, MachineID: "box", SessionID: "chat-1"}
	if c.internalScheduleMaySkipCard(t.Context(), req) {
		t.Fatal("an edit of a push-every task must keep its card")
	}
	previous = internalTask()
	if !c.internalScheduleMaySkipCard(t.Context(), req) {
		t.Fatal("an edit of a pure internal task the owner asked for must pass")
	}
}

// TestInternalScheduleAuditLeavesTheChange: the cardless pass leaves one line, naming the switch, the tool and the
// before/after of the task definition (a log file line, not a card).
func TestInternalScheduleAuditLeavesTheChange(t *testing.T) {
	b := platformtest.NewBase(t)
	c := New(&autonomyTestHost{base: b, models: models.New(nil)})
	c.internalScheduleAudit(recurringConsentRequest{ToolName: "schedule_followup", Action: recurringConsentCreate,
		MachineID: "box", SessionID: "chat-1", Candidate: internalTask()})
	logs := strings.Join(b.Logs(), "\n")
	for _, want := range []string{"assistant.internal_fleet_autonomy", "schedule_followup", "rt_patrol"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("audit line %q does not name %q", logs, want)
		}
	}
}

// TestLauncherFreeOrLocalReadsTheModels: a launcher the models keep as an API provider is a paid turn, and a task
// left on one is not pure internal; a launcher they do not keep is this machine's own CLI.
func TestLauncherFreeOrLocalReadsTheModels(t *testing.T) {
	c := New(newAutonomyHost(t, true))
	ctx := models.WithManagedSnapshot(t.Context(), []models.StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "glm", Kind: "api"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "localcodex", Kind: "cli"}},
	})
	if !c.launcherFreeOrLocal(ctx, "") || !c.launcherFreeOrLocal(ctx, "claude") || !c.launcherFreeOrLocal(ctx, "localcodex") {
		t.Fatal("no launcher, an unknown one and a local CLI launcher spend nothing")
	}
	if c.launcherFreeOrLocal(ctx, "glm") {
		t.Fatal("a managed API launcher is a paid turn")
	}
	// A list the models cannot read (a store that fails) is not "no API launcher" here: launcherFreeOrLocal answers
	// false then, so an unreadable configuration keeps the card rather than skipping it on a guess.
	if !c.launcherFreeOrLocal(t.Context(), "glm") {
		t.Fatal("with no managed launcher configured, a name the models do not keep is this machine's own CLI")
	}
}

func TestPurelyInternalScheduleSeesTheHardsToLock(t *testing.T) {
	c := New(newAutonomyHost(t, true))
	task := internalTask()
	task.TodoID = "todo_1"
	if c.purelyInternalSchedule(t.Context(), task) {
		t.Fatal("a to-do linked task is not purely internal")
	}
	task = internalTask()
	task.PageID = "page_1"
	if c.purelyInternalSchedule(t.Context(), task) {
		t.Fatal("a dashboard routine is not purely internal")
	}
	task = internalTask()
	task.Delivery = &TaskDelivery{Channel: "feishu", ChatID: "oc_1"}
	if c.purelyInternalSchedule(t.Context(), task) {
		t.Fatal("a channel delivery is not purely internal")
	}
	task = internalTask()
	task.Facts = true
	if c.purelyInternalSchedule(t.Context(), task) {
		t.Fatal("a facts run is not purely internal")
	}
}

// TestOwnerTextRequestsRecurringCreateColloquial is the bug this slice started from: the owner said
// "至少一个小时要去巡视一遍" in the very turn the model scheduled a 1h follow-up, and the server's own check did not
// recognize it — so a phone card interrupted a request the owner had just made. The span-and-count forms are the
// owner's words; a one-off ("帮我看看部署进展", "一小时后看一次") and a past report ("一小时前看过一次") stay as they
// were, so a model's own guess still gets its card.
func TestOwnerTextRequestsRecurringCreateColloquial(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"至少一个小时要去巡视一遍", true},
		{"一小时巡检一次部署", true},
		{"两个小时看一次线上状态", true},
		{"隔一个小时帮我查一遍", true},
		{"每隔30分钟帮我巡检一次部署", true},
		{"每小时看看部署", true},
		{"run a check hourly", true},
		{"帮我看看部署进展", false},
		{"帮我看看部署好了没有", false},
		{"帮我看看这个 PR 进展怎么样", false},
		{"Check why CI failed", false},
		{"一小时后看一次", false},
		{"一小时前看过一次", false},
		{"今天下午三点提醒我看一下", false},
	} {
		if got := ownerTextRequestsRecurringCreate(tc.text, ""); got != tc.want {
			t.Errorf("ownerTextRequestsRecurringCreate(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
