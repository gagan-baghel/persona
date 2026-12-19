package schedule

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type waitingSkipTestHost struct {
	*busyScheduleHost
	webBase    string
	waitKey    string
	redact     bool
	interactFn func(id string) (proto.Interaction, bool)
}

func (h *waitingSkipTestHost) WebBase(context.Context) string { return h.webBase }
func (h *waitingSkipTestHost) WaitKey(string, string, proto.Session) string {
	return h.waitKey
}
func (h *waitingSkipTestHost) ExitRedact(context.Context, string, string, string) bool {
	return h.redact
}
func (h *waitingSkipTestHost) RedactedNotice(_ context.Context, _ i18n.Lang, _ string) (string, string) {
	return "Private task", "Open Persona to check."
}
func (h *waitingSkipTestHost) AppCall(_ context.Context, app, method string, params, out any) error {
	if app == assistantwire.AppInteractions && method == assistantwire.InteractionsGet && h.interactFn != nil {
		raw, _ := json.Marshal(params)
		var req struct {
			ID string `json:"interaction_id"`
		}
		_ = json.Unmarshal(raw, &req)
		ix, ok := h.interactFn(req.ID)
		resp, _ := json.Marshal(map[string]any{"ok": ok, "interaction": ix})
		if out != nil {
			return json.Unmarshal(resp, out)
		}
	}
	return nil
}

func newWaitingSkipHarness(t *testing.T, task Task, sess proto.Session, webBase, waitKey string) (*Component, *waitingSkipTestHost) {
	t.Helper()
	_, baseHost, _ := newBusyScheduleHarness(t, task.ID, sess)
	wh := &waitingSkipTestHost{
		busyScheduleHost: baseHost,
		webBase:          webBase,
		waitKey:          waitKey,
	}
	c := NewWithFeatures(wh, nil, nil, wh.PushRoutine)
	c.sched.Loaded = true
	c.sched.Tasks = []Task{task}
	return c, wh
}

func TestTellWaitingSkipIncludesDirectLinkAndBlockingCardContext(t *testing.T) {
	task := Task{
		ID: "rt-msg", Title: "Daily standup check", Prompt: "routine", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, MachineID: "mac", RunMachineID: "mac", RunSessionID: "own-conv-1",
	}
	sess := proto.Session{
		MachineID: "mac", SessionID: "own-conv-1", Assistant: true,
		Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	c, h := newWaitingSkipHarness(t, task, sess, "https://hub.example", "own-conv-1|ix_perm_1")
	h.interactFn = func(id string) (proto.Interaction, bool) {
		if id != "ix_perm_1" {
			return proto.Interaction{}, false
		}
		return proto.Interaction{
			ID:           "ix_perm_1",
			MachineID:    "mac",
			SessionID:    "own-conv-1",
			Kind:         proto.IxPermission,
			ToolName:     "message_send",
			OutwardWrite: true,
			Summary:      "Send this message?\nChannel: feishu\nChat: Engineering (oc_eng)\nSender: Bot\n\nMessage text:\nStandup summary",
			EditableText: "Standup summary",
		}, true
	}

	c.TellWaitingSkipRun(t.Context(), task, assistantwire.Device{ID: "mac", Name: "mac"}, "run-skip-1")

	if h.pushCount() != 1 {
		t.Fatalf("push count = %d, want 1", h.pushCount())
	}
	got := h.pushes[0]
	if got.ID != waitingSkipNotifID("run-skip-1") {
		t.Errorf("notification ID = %q, want %q", got.ID, waitingSkipNotifID("run-skip-1"))
	}
	if got.Link != "/persona/own-conv-1" {
		t.Errorf("notification Link = %q, want /persona/own-conv-1", got.Link)
	}
	if !assistantwire.PushLinkOK(got.Link) {
		t.Errorf("notification Link %q fails PushLinkOK", got.Link)
	}
	for _, want := range []string{"https://hub.example/persona/own-conv-1", "message_send", "Engineering"} {
		if !strings.Contains(got.Body, want) {
			t.Errorf("skip notice body %q lacks %q", got.Body, want)
		}
	}
}

func TestTellWaitingSkipNonOutboundPermissionNamesNoCommandOrSecret(t *testing.T) {
	task := Task{
		ID: "rt-bash", Title: "Build check", Prompt: "routine", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, MachineID: "mac", RunMachineID: "mac", RunSessionID: "own-conv-2",
	}
	sess := proto.Session{
		MachineID: "mac", SessionID: "own-conv-2", Assistant: true,
		Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	c, h := newWaitingSkipHarness(t, task, sess, "https://hub.example", "own-conv-2|ix_bash_1")
	h.interactFn = func(string) (proto.Interaction, bool) {
		return proto.Interaction{
			ID:        "ix_bash_1",
			Kind:      proto.IxPermission,
			ToolName:  "Bash",
			Summary:   "rm -rf /private/SECRET-PATH",
			Reason:    "SECRET-REASON",
			ToolInput: json.RawMessage(`{"command":"rm -rf /private/SECRET-PATH"}`),
		}, true
	}

	c.TellWaitingSkipRun(t.Context(), task, assistantwire.Device{ID: "mac", Name: "mac"}, "run-skip-2")

	if h.pushCount() != 1 {
		t.Fatalf("push count = %d, want 1", h.pushCount())
	}
	got := h.pushes[0]
	if got.Link != "/persona/own-conv-2" {
		t.Errorf("Link = %q, want /persona/own-conv-2", got.Link)
	}
	if !strings.Contains(got.Body, "Bash") || !strings.Contains(got.Body, "https://hub.example/persona/own-conv-2") {
		t.Errorf("body = %q, want tool name and direct web link", got.Body)
	}
	for _, secret := range []string{"rm -rf", "SECRET-PATH", "SECRET-REASON"} {
		if strings.Contains(got.Body, secret) {
			t.Errorf("skip notice leaked %q: %q", secret, got.Body)
		}
	}
}

func TestTellWaitingSkipExitRedactedOmitsBlockingCardContext(t *testing.T) {
	task := Task{
		ID: "rt-redacted", Title: "Medical follow-up", Prompt: "routine", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, MachineID: "mac", RunMachineID: "mac", RunSessionID: "own-conv-3",
	}
	sess := proto.Session{
		MachineID: "mac", SessionID: "own-conv-3", Assistant: true,
		Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	c, h := newWaitingSkipHarness(t, task, sess, "https://hub.example", "own-conv-3|ix_priv_1")
	h.redact = true
	h.interactFn = func(string) (proto.Interaction, bool) {
		return proto.Interaction{
			ID:           "ix_priv_1",
			Kind:         proto.IxPermission,
			ToolName:     "message_send",
			OutwardWrite: true,
			Summary:      "Send this message?\nChannel: feishu\nChat: Clinic Secret\nSender: Bot\n\nMessage text:\nLab results",
			EditableText: "Lab results",
		}, true
	}

	c.TellWaitingSkipRun(t.Context(), task, assistantwire.Device{ID: "mac", Name: "mac"}, "run-skip-3")

	if h.pushCount() != 1 {
		t.Fatalf("push count = %d, want 1", h.pushCount())
	}
	got := h.pushes[0]
	if got.Link != "/persona/own-conv-3" {
		t.Errorf("redacted skip still links to conversation path; got %q", got.Link)
	}
	for _, secret := range []string{"Clinic Secret", "Lab results", "Medical follow-up"} {
		if strings.Contains(got.Title+"\n"+got.Body, secret) {
			t.Errorf("redacted skip leaked %q: title=%q body=%q", secret, got.Title, got.Body)
		}
	}
}

func TestTellWaitingSkipNonAssistantSessionUsesSessionDeepLink(t *testing.T) {
	task := Task{
		ID: "rt-agent", Title: "Agent check", Prompt: "routine", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, MachineID: "mac", SessionID: "agent-1", RunMachineID: "mac", RunSessionID: "agent-1",
	}
	sess := proto.Session{
		MachineID: "mac", SessionID: "agent-1", Assistant: false,
		Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	c, h := newWaitingSkipHarness(t, task, sess, "https://hub.example", "agent-1|needs_you@2027-01-02T10:00:00Z")

	c.TellWaitingSkipRun(t.Context(), task, assistantwire.Device{ID: "mac", Name: "mac"}, "run-skip-4")

	if h.pushCount() != 1 {
		t.Fatalf("push count = %d, want 1", h.pushCount())
	}
	got := h.pushes[0]
	if got.Link != "/s/mac/agent-1" {
		t.Errorf("Link = %q, want /s/mac/agent-1", got.Link)
	}
	if !strings.Contains(got.Body, "https://hub.example/s/mac/agent-1") {
		t.Errorf("Body = %q, want direct web link", got.Body)
	}
}

func TestTellWaitingSkipQuestionCardAndLocaleParity(t *testing.T) {
	task := Task{
		ID: "rt-q", Title: "Release check", Prompt: "routine", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, MachineID: "mac", RunMachineID: "mac", RunSessionID: "own-conv-q",
	}
	sess := proto.Session{
		MachineID: "mac", SessionID: "own-conv-q", Assistant: true,
		Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	c, h := newWaitingSkipHarness(t, task, sess, "https://hub.example", "own-conv-q|ix_q_1")
	h.interactFn = func(string) (proto.Interaction, bool) {
		return proto.Interaction{
			ID:        "ix_q_1",
			Kind:      proto.IxQuestion,
			Questions: []proto.Question{{Question: "Ship canary to 10%?"}},
		}, true
	}

	c.TellWaitingSkipRun(t.Context(), task, assistantwire.Device{ID: "mac", Name: "mac"}, "run-skip-q")
	if h.pushCount() != 1 {
		t.Fatalf("push count = %d, want 1", h.pushCount())
	}
	got := h.pushes[0]
	for _, want := range []string{"Ship canary to 10%?", "https://hub.example/persona/own-conv-q"} {
		if !strings.Contains(got.Body, want) {
			t.Errorf("question skip body %q lacks %q", got.Body, want)
		}
	}

	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		for _, key := range []string{
			"waiting_skipped_blocking_tool",
			"waiting_skipped_blocking_tool_target",
			"waiting_skipped_blocking_question",
			"waiting_skipped_open_link",
		} {
			rendered := i18n.T(lang, "assistant-schedule."+key, i18n.Args{
				"tool": "message_send", "target": "Engineering", "question": "Proceed?", "url": "https://hub.example/persona/x",
			})
			if rendered == "" || rendered == "assistant-schedule."+key || strings.Contains(rendered, "{") {
				t.Errorf("%s incomplete %s: %q", lang, key, rendered)
			}
		}
	}
}
