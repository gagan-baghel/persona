package convswitch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestChatSwitchReceipts(t *testing.T) {
	if chatOperationID(" message ") != "fb_sw_message" {
		t.Fatal("unexpected operation id")
	}
	prefix := strings.Repeat("a", 130)
	if a, b := chatOperationID(prefix+"1"), chatOperationID(prefix+"2"); !strings.HasPrefix(a, "fb_sw_h_") || chatOperationID(strings.TrimPrefix(a, "fb_sw_")) == a || len(a) > 128 || a == b || a != chatOperationID(prefix+"1") {
		t.Fatal(a, b)
	}
	for _, outcome := range []string{Switched, Switching, Queued, Refused} {
		r := chatResult(ConversationSwitchItem{Outcome: outcome, Reason: "internal"})
		if string(r.Outcome) != outcome || r.Outcome == assistantwire.ChatRefused && (r.ReasonKey == "" || r.ReasonKey == "internal") {
			t.Fatal(r)
		}
	}
}

type chatHost struct {
	fakeHost
	switches ConversationSwitch
}

func (h chatHost) ConversationSwitch() ConversationSwitch { return h.switches }
func (h chatHost) Models() SwitchModels                   { return chatModels{} }

type chatModels struct{ SwitchModels }

func (chatModels) ExecDecl(context.Context) models.ExecDecl { return models.ExecDecl{} }

type chatSwitches struct {
	ConversationSwitch
	mode   string
	resets []OperationKey
}

func (s *chatSwitches) Inspect(_ context.Context, k OperationKey, row proto.Session) (SwitchSnapshot, error) {
	return NewSnapshot(k.ref, row, nil, models.ConversationExecution{Machine: k.ref.MachineID, PermissionMode: s.mode}, time.Time{})
}
func (s *chatSwitches) Observe(context.Context, OperationKey) (Receipt, error) { return Receipt{}, nil }
func (s *chatSwitches) Apply(_ context.Context, q ConditionalSwitch) (Receipt, error) {
	if !q.Reset() {
		return Receipt{}, errNoFake
	}
	s.resets = append(s.resets, q.Operation())
	return q.Operation().Accepted(""), nil
}

func TestChatSwitchResetReplaysOnce(t *testing.T) {
	ctx := t.Context()
	b := platformtest.NewBase(t)
	b.SetSessions("server", proto.Session{SessionID: "side", Assistant: true})
	mh := &chatSwitches{}
	c := New(chatHost{fakeHost: fakeHost{FakeBase: b}, switches: mh})
	q := assistantwire.ChatModelSwitchReq{Target: assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, MachineID: "server", SessionID: "side"}, MessageID: "one", Reset: true}
	for range 2 {
		got, err := c.ChatSwitch(ctx, q)
		if err != nil || got.Outcome != assistantwire.ChatSwitched {
			t.Fatal(got, err)
		}
	}
	if len(mh.resets) != 1 {
		t.Fatalf("logical resets = %v", mh.resets)
	}
	q.MessageID = "two"
	b.SetSessions("server", proto.Session{SessionID: "side", Assistant: true, Archived: true})
	if got, err := c.ChatSwitch(ctx, q); err != nil || got.Outcome != assistantwire.ChatRefused || len(mh.resets) != 1 {
		t.Fatal(got, err)
	}
}

// A batch re-resolves the target after the confirmation returns. An inherited
// permission change cannot ride along on approval of the same conversation ID.
func TestSwitchRequiresConfirmationForExpandedPermission(t *testing.T) {
	b := platformtest.NewBase(t)
	h := &chatSwitches{mode: "plan"}
	c := New(chatHost{fakeHost: fakeHost{b}, switches: h})
	a := ConversationsSwitchArgs{Machine: "server", ConversationIDs: []string{"side"}, Launcher: proto.ExternalLauncherPrefix + strings.Repeat("a", 32)}
	resolve := func(context.Context, string, string) (proto.Session, error) {
		return proto.Session{Assistant: true, SessionID: "side", MachineID: "server", Status: proto.StatusIdle}, nil
	}
	report, _, err := c.ExecuteSwitches(t.Context(), a, "", resolve, func(string) (bool, string, error) {
		h.mode = "bypassPermissions"
		return true, "", nil
	})
	if err != nil || report.BatchID != "" || len(report.Items) != 1 || report.Items[0].Outcome != Refused || !strings.Contains(report.Items[0].Reason, "confirm") {
		t.Fatalf("a wider target requires fresh confirmation: %+v %v", report, err)
	}
}
