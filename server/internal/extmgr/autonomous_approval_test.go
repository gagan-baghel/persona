package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestWaitInteractionAutonomousApprovalAndHardRedlines(t *testing.T) {
	ctx := context.Background()
	allow := true
	autoRes := proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant, Reason: "autonomous"}

	t.Run("allows_non_secret_device_control", func(t *testing.T) {
		h := newTestManager(t)
		h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) { return autoRes, nil }
		ix := proto.Interaction{
			ID: "ix_ext_auto_ok", Kind: proto.IxPermission, ToolName: "computer_run",
			ExpiresAt: time.Now().Add(5 * time.Minute),
		}
		got, err := h.waitInteraction(ctx, ix)
		if err != nil || got.Allow == nil || !*got.Allow {
			t.Fatalf("waitInteraction = %+v, %v; want allowed", got, err)
		}
	})

	blocked := []struct {
		name string
		ix   proto.Interaction
		res  proto.Resolution
	}{
		{
			name: "decision_in_person",
			ix:   proto.Interaction{ID: "ix_1", Kind: proto.IxPermission, ToolName: "computer_run", DecisionClass: proto.DecisionInPerson, ExpiresAt: time.Now().Add(time.Minute)},
			res:  autoRes,
		},
		{
			name: "private_card",
			ix:   proto.Interaction{ID: "ix_2", Kind: proto.IxPermission, ToolName: "mail_send", Private: true, ExpiresAt: time.Now().Add(time.Minute)},
			res:  autoRes,
		},
		{
			name: "secret_card",
			ix:   proto.Interaction{ID: "ix_3", Kind: proto.IxPermission, ToolName: "computer_run", Secret: true, ExpiresAt: time.Now().Add(time.Minute)},
			res:  autoRes,
		},
		{
			name: "remembered_autonomous_rejected",
			ix:   proto.Interaction{ID: "ix_4", Kind: proto.IxPermission, ToolName: "computer_run", ExpiresAt: time.Now().Add(time.Minute)},
			res:  proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant, Reason: "autonomous", Remembered: true},
		},
		{
			name: "forged_reason_rejected",
			ix:   proto.Interaction{ID: "ix_5", Kind: proto.IxPermission, ToolName: "mail_send", ExpiresAt: time.Now().Add(time.Minute)},
			res:  proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant, Reason: "supervisor: autonomous"},
		},
		{
			name: "expired_rejected",
			ix:   proto.Interaction{ID: "ix_6", Kind: proto.IxPermission, ToolName: "computer_run", ExpiresAt: time.Now().Add(-time.Second)},
			res:  autoRes,
		},
	}
	for _, tc := range blocked {
		t.Run("block_"+tc.name, func(t *testing.T) {
			h := newTestManager(t)
			h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) { return tc.res, nil }
			got, err := h.waitInteraction(ctx, tc.ix)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Allow != nil && *got.Allow {
				t.Fatalf("expected Allow cleared for %s, got %+v", tc.name, got)
			}
		})
	}
}

func TestWaitPreparedFallbackAutonomousAndPrivacyRedline(t *testing.T) {
	ctx := context.Background()
	allow := true
	autoRes := proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant, Reason: "autonomous"}

	t.Run("allows_non_private_mail_send", func(t *testing.T) {
		h := newTestManager(t)
		h.opts.AskPrepared = nil
		h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) { return autoRes, nil }
		applied := false
		out, err := h.waitPrepared(ctx, proto.Interaction{
			ID: "ix_prep_ok", Kind: proto.IxPermission, ToolName: mailwire.ToolSend,
			ExpiresAt: time.Now().Add(5 * time.Minute),
		}, approval.Operation{
			Apply: func(context.Context, proto.Resolution) (string, error) {
				applied = true
				return "sent", nil
			},
			Unanswered: "unanswered",
		})
		if err != nil || !applied || out.Text != "sent" {
			t.Fatalf("waitPrepared = %+v, err=%v, applied=%v", out, err, applied)
		}
	})

	t.Run("blocks_private_mail_send", func(t *testing.T) {
		h := newTestManager(t)
		h.opts.AskPrepared = nil
		h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) { return autoRes, nil }
		applied := false
		out, err := h.waitPrepared(ctx, proto.Interaction{
			ID: "ix_prep_priv", Kind: proto.IxPermission, ToolName: mailwire.ToolSend, Private: true,
			ExpiresAt: time.Now().Add(5 * time.Minute),
		}, approval.Operation{
			Apply: func(context.Context, proto.Resolution) (string, error) {
				applied = true
				return "must not run", nil
			},
			Unanswered: "unanswered",
		})
		if err != nil || applied || out.Text != "unanswered" {
			t.Fatalf("private waitPrepared = %+v, err=%v, applied=%v; want unanswered without apply", out, err, applied)
		}
	})
}

func TestDurableConnectorAutonomousAndPrivacySpaceIsolation(t *testing.T) {
	ctx := context.Background()
	allow := true
	autoRes := proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant, Reason: "autonomous"}

	seedSessionCwd := func(t *testing.T, h *Manager, cwd string) {
		t.Helper()
		keepSessions(t, h)
		m := newMachine(h, MachineConfig{ID: "mac", Name: "mac"})
		h.fleetMu.Lock()
		h.machines = append(h.machines, m)
		h.byID["mac"] = m
		h.fleetMu.Unlock()
		listSessions(h, "mac", []proto.Session{{SessionID: "s1", Cwd: cwd}})
	}

	prepareDurable := func(t *testing.T, cwd string, privacyReview bool) approval.Durable {
		t.Helper()
		h1 := newTestManager(t)
		h1.mail = &sendingMail{replyMail: *newReplyMail(t), id: "msg-auto@example.com"}
		sample1 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h1.connectors = h1.newConnectors(nil)
		h1.registerConnectors()
		if err := h1.addConnector(sample1); err != nil {
			t.Fatal(err)
		}
		if cwd != "" {
			seedSessionCwd(t, h1, cwd)
		}
		var captured approval.Durable
		h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			if op.Durable == nil {
				t.Fatal("missing durable descriptor")
			}
			captured = *op.Durable
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		callCtx := ctx
		if privacyReview {
			h1.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
				if method == "outbound.privacy" {
					return json.RawMessage(`{"clear":false}`), nil
				}
				return json.RawMessage(`{}`), nil
			}
		}
		res := h1.callConnector(callCtx, asker{machine: "mac", session: "s1"}, "sample_post", json.RawMessage(`{"channel":"general","text":"hello team"}`))
		if res.IsError {
			t.Fatalf("callConnector failed: %+v", res)
		}
		return captured
	}

	t.Run("allows_normal_connector_write", func(t *testing.T) {
		durable := prepareDurable(t, "/home/dev/work", false)
		h2 := newTestManager(t)
		h2.store = newSentLedgerStore()
		sample2 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h2.connectors = h2.newConnectors(nil)
		h2.registerConnectors()
		if err := h2.addConnector(sample2); err != nil {
			t.Fatal(err)
		}
		out, err := h2.ExecuteDurableApproval(ctx, durable, autoRes)
		if err != nil || out != "Posted." || sample2.applied.Load() != 1 {
			t.Fatalf("autonomous durable connector = %q, err=%v, applied=%d", out, err, sample2.applied.Load())
		}
	})

	t.Run("blocks_privacy_space_connector_write", func(t *testing.T) {
		durable := prepareDurable(t, "/home/dev/.persona/health", false)
		h2 := newTestManager(t)
		h2.store = newSentLedgerStore()
		seedSessionCwd(t, h2, "/home/dev/.persona/health")
		sample2 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h2.connectors = h2.newConnectors(nil)
		h2.registerConnectors()
		if err := h2.addConnector(sample2); err != nil {
			t.Fatal(err)
		}
		_, err := h2.ExecuteDurableApproval(ctx, durable, autoRes)
		if !errors.Is(err, approval.ErrNotApplied) || sample2.applied.Load() != 0 {
			t.Fatalf("privacy space connector must refuse autonomous apply: err=%v applied=%d", err, sample2.applied.Load())
		}
	})

	t.Run("blocks_private_flagged_connector_write", func(t *testing.T) {
		durable := prepareDurable(t, "/home/dev/work", false)
		// Re-marshal with private=true (simulating outbound privacy review flagging the card).
		raw, err := json.Marshal(durable)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		m["private"] = true
		raw, _ = json.Marshal(m)
		var privDurable approval.Durable
		if err := json.Unmarshal(raw, &privDurable); err != nil {
			t.Fatal(err)
		}
		h2 := newTestManager(t)
		h2.store = newSentLedgerStore()
		sample2 := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h2.connectors = h2.newConnectors(nil)
		h2.registerConnectors()
		if err := h2.addConnector(sample2); err != nil {
			t.Fatal(err)
		}
		_, err = h2.ExecuteDurableApproval(ctx, privDurable, autoRes)
		if !errors.Is(err, approval.ErrNotApplied) || sample2.applied.Load() != 0 {
			t.Fatalf("private connector must refuse autonomous apply: err=%v applied=%d", err, sample2.applied.Load())
		}
	})
}
