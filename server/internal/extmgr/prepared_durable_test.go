package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExtmgrDurableConnectorMailSendMoveAndWriteAcrossFreshManager(t *testing.T) {
	t.Run("mail_send", func(t *testing.T) {
		runDurableConnectorCase(t, mailwire.ToolSend, `{"account_id":"acc1","to":[{"email":"someone@example.com"}],"subject":"Weekly notes","text":"See details"}`, "Mail sent to someone@example.com.", true)
	})
	t.Run("mail_move", func(t *testing.T) {
		runDurableConnectorCase(t, mailwire.ToolMove, `{"account_id":"acc1","mailbox":"INBOX","to":"archive","uid":7,"uid_validity":2}`, `{"mailbox":"Archive","uid":8,"uid_validity":3}`, false)
	})
	t.Run("connector_write", func(t *testing.T) {
		runDurableConnectorCase(t, "sample_post", `{"channel":"general","text":"hello team"}`, "Posted.", true)
	})
}

type jsonMailMove struct {
	Mail
	applied atomic.Int32
}

func (m *jsonMailMove) PrepareMove(_ context.Context, args json.RawMessage) (string, mailwire.PreparedMove, error) {
	var in struct {
		AccountID   string `json:"account_id"`
		Mailbox     string `json:"mailbox"`
		UID         int    `json:"uid"`
		UIDValidity int    `json:"uid_validity"`
		To          string `json:"to"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.AccountID != "acc1" || in.Mailbox != "INBOX" || in.UID != 7 || in.UIDValidity != 2 || in.To != "archive" {
		return "", nil, errors.New("unexpected move arguments: " + string(args))
	}
	return mailMoveSummary, func(context.Context) (mailwire.MoveOutcome, error) {
		m.applied.Add(1)
		return mailwire.MoveOutcome{Single: &mailwire.MoveResult{Mailbox: "Archive", UID: 8, UIDValidity: 3}}, nil
	}, nil
}

func runDurableConnectorCase(t *testing.T, tool, args, wantResult string, wantSentLedger bool) {
	t.Helper()
	ctx := context.Background()

	// Manager 1 prepares the card and detaches (simulating 75s release before restart).
	h1 := newTestManager(t)
	mailSend1 := &sendingMail{replyMail: *newReplyMail(t), id: "msg-1@example.com"}
	mailMove1 := &jsonMailMove{Mail: mailSend1}
	if tool == mailwire.ToolMove {
		h1.mail = mailMove1
	} else {
		h1.mail = mailSend1
	}
	sample1 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
	h1.connectors = h1.newConnectors(nil)
	h1.registerConnectors()
	if err := h1.addConnector(sample1); err != nil {
		t.Fatal(err)
	}

	var capturedRaw []byte
	h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		if op.Durable == nil {
			t.Fatalf("%s did not produce a Durable descriptor", tool)
		}
		raw, err := json.Marshal(*op.Durable)
		if err != nil {
			t.Fatalf("marshal durable: %v", err)
		}
		capturedRaw = raw
		return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
	}
	res := h1.callConnector(ctx, asker{machine: "mac", session: "s1"}, tool, json.RawMessage(args))
	if res.IsError || len(res.Content) == 0 || res.Content[0].Text != approval.WaitingText {
		t.Fatalf("callConnector = %+v, want WaitingText", res)
	}
	if len(mailSend1.sent) != 0 || mailMove1.applied.Load() != 0 || sample1.applied.Load() != 0 {
		t.Fatalf("manager 1 executed before confirmation")
	}

	// Decode on a brand-new Manager 2 with zero shared closures.
	var restored approval.Durable
	if err := json.Unmarshal(capturedRaw, &restored); err != nil {
		t.Fatalf("unmarshal durable: %v", err)
	}
	h2 := newTestManager(t)
	ledger2 := newSentLedgerStore()
	h2.store = ledger2
	mailSend2 := &sendingMail{replyMail: *newReplyMail(t), id: "msg-2@example.com"}
	mailMove2 := &jsonMailMove{Mail: mailSend2}
	if tool == mailwire.ToolMove {
		h2.mail = mailMove2
	} else {
		h2.mail = mailSend2
	}
	sample2 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
	h2.connectors = h2.newConnectors(nil)
	h2.registerConnectors()
	if err := h2.addConnector(sample2); err != nil {
		t.Fatal(err)
	}

	allow := true
	out, err := h2.ExecuteDurableApproval(ctx, restored, proto.Resolution{Allow: &allow})
	if err != nil {
		t.Fatalf("ExecuteDurableApproval(%s): %v", tool, err)
	}
	if out != wantResult {
		t.Fatalf("output = %q, want %q", out, wantResult)
	}
	switch tool {
	case mailwire.ToolSend:
		if len(mailSend2.sent) != 1 {
			t.Fatalf("mail_send applied = %d, want 1", len(mailSend2.sent))
		}
	case mailwire.ToolMove:
		if mailMove2.applied.Load() != 1 {
			t.Fatalf("mail_move applied = %d, want 1", mailMove2.applied.Load())
		}
	default:
		if sample2.applied.Load() != 1 {
			t.Fatalf("sample_post applied = %d, want 1", sample2.applied.Load())
		}
	}
	if wantSentLedger && len(ledger2.rows) != 1 {
		t.Fatalf("sent ledger rows = %d, want 1", len(ledger2.rows))
	}
}

type driftingMailMove struct {
	Mail
	summary string
	applied atomic.Int32
}

func (m *driftingMailMove) PrepareMove(_ context.Context, _ json.RawMessage) (string, mailwire.PreparedMove, error) {
	return m.summary, func(context.Context) (mailwire.MoveOutcome, error) {
		m.applied.Add(1)
		return mailwire.MoveOutcome{Single: &mailwire.MoveResult{Mailbox: "Archive", UID: 8, UIDValidity: 3}}, nil
	}, nil
}

func TestExtmgrDurablePreExecutionRechecks(t *testing.T) {
	ctx := context.Background()

	t.Run("mail_move detects target drift on restored manager", func(t *testing.T) {
		h1 := newTestManager(t)
		h1.mail = &driftingMailMove{Mail: &sendingMail{replyMail: *newReplyMail(t)}, summary: mailMoveSummary}
		h1.connectors = h1.newConnectors(nil)
		h1.registerConnectors()
		var captured approval.Durable
		h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			captured = *op.Durable
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		h1.callConnector(ctx, asker{machine: "mac", session: "s1"}, mailwire.ToolMove, json.RawMessage(mailMoveArgs))

		// Manager 2 sees a different PrepareMove summary (e.g. destination or subject changed).
		h2 := newTestManager(t)
		mail2 := &driftingMailMove{Mail: &sendingMail{replyMail: *newReplyMail(t)}, summary: `Move an email in "me@example.com" from "INBOX" to "Trash"`}
		h2.mail = mail2
		h2.connectors = h2.newConnectors(nil)
		h2.registerConnectors()
		allow := true
		if _, err := h2.ExecuteDurableApproval(ctx, captured, proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrStale) {
			t.Fatalf("drifted mail_move err = %v, want ErrStale", err)
		}
		if mail2.applied.Load() != 0 {
			t.Fatalf("drifted mail_move executed %d times", mail2.applied.Load())
		}
	})

	t.Run("disabled connector, expired card, and private remembered grant block restored execution", func(t *testing.T) {
		h1 := newTestManager(t)
		sample1 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h1.connectors = h1.newConnectors(nil)
		if err := h1.addConnector(sample1); err != nil {
			t.Fatal(err)
		}
		var captured approval.Durable
		h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			captured = *op.Durable
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		h1.callConnector(ctx, asker{machine: "mac", session: "s1"}, "sample_post", json.RawMessage(`{"channel":"general","text":"hi"}`))

		h2 := newTestManager(t)
		sample2 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h2.connectors = h2.newConnectors(nil)
		if err := h2.addConnector(sample2); err != nil {
			t.Fatal(err)
		}
		if err := h2.connectors.SetEnabled("sample", false); err != nil {
			t.Fatal(err)
		}
		allow := true
		if _, err := h2.ExecuteDurableApproval(ctx, captured, proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("disabled connector err = %v, want ErrNotApplied", err)
		}
		if sample2.applied.Load() != 0 {
			t.Fatalf("disabled connector applied %d times", sample2.applied.Load())
		}

		// Re-enable connector, but set expiry in the past: must reject without applying.
		if err := h2.connectors.SetEnabled("sample", true); err != nil {
			t.Fatal(err)
		}
		expired := captured.WithExpiresAt(time.Now().Add(-time.Second))
		if _, err := h2.ExecuteDurableApproval(ctx, expired, proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("expired durable err = %v, want ErrNotApplied", err)
		}
		// Private flag refuses remembered resolution.
		priv := captured.WithPolicy(proto.DecisionOutward, true, false)
		if _, err := h2.ExecuteDurableApproval(ctx, priv, proto.Resolution{Allow: &allow, Remembered: true}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("private remembered durable err = %v, want ErrNotApplied", err)
		}
		if sample2.applied.Load() != 0 {
			t.Fatalf("blocked connector applied %d times", sample2.applied.Load())
		}
	})

	t.Run("extmgr persona_settings survives restart and detects drift", func(t *testing.T) {
		st := newMemSettingsStore()
		h1 := newTestManager(t)
		h1.store = st
		var captured approval.Durable
		h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			if op.Durable == nil {
				t.Fatal("expected durable descriptor for inbox.rules")
			}
			captured = *op.Durable
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		out, err := h1.toolPersonaSettings(ctx, "mac", "s1", json.RawMessage(`{"action":"set","key":"inbox.rules","value":"prioritize receipts"}`))
		if err != nil || out != approval.WaitingText {
			t.Fatalf("toolPersonaSettings = (%q, %v), want WaitingText", out, err)
		}

		h2 := newTestManager(t)
		h2.store = st
		allow := true
		applied, err := h2.ExecuteDurableApproval(ctx, captured, proto.Resolution{Allow: &allow})
		if err != nil || !strings.Contains(applied, "updated") {
			t.Fatalf("ExecuteDurableApproval(inbox.rules) = (%q, %v)", applied, err)
		}
		if got := h2.inboxRules(ctx); got != "prioritize receipts" {
			t.Fatalf("persisted inbox.rules = %q", got)
		}
		// Running the same descriptor again after state changed detects drift (ErrStale).
		if _, err := h2.ExecuteDurableApproval(ctx, captured, proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrStale) {
			t.Fatalf("replayed stale setting err = %v, want ErrStale", err)
		}
	})
}

type memSettingsStore struct {
	*sentLedgerStore
	settings map[string]json.RawMessage
}

func newMemSettingsStore() *memSettingsStore {
	return &memSettingsStore{sentLedgerStore: newSentLedgerStore(), settings: map[string]json.RawMessage{}}
}

func (m *memSettingsStore) Setting(_ context.Context, key string, out any) (bool, error) {
	raw, ok := m.settings[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memSettingsStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.settings[key] = raw
	return nil
}
