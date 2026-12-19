package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type toggleStatusConnector struct {
	mu      sync.Mutex
	status  connector.Status
	applied atomic.Int32
}

func (*toggleStatusConnector) ID() string   { return "sample" }
func (*toggleStatusConnector) Name() string { return "Sample" }
func (*toggleStatusConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus, connector.CapActions}}
}
func (c *toggleStatusConnector) Status(context.Context) connector.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}
func (c *toggleStatusConnector) setStatus(st connector.Status) {
	c.mu.Lock()
	c.status = st
	c.mu.Unlock()
}
func (*toggleStatusConnector) Actions() []proto.Tool {
	return []proto.Tool{{Name: "sample_post"}}
}
func (*toggleStatusConnector) Describe(context.Context, string, json.RawMessage) (connector.Action, string, error) {
	return connector.Action{Name: "sample_post", Visible: "channel members"}, "Post sample update", nil
}
func (c *toggleStatusConnector) Do(context.Context, string, json.RawMessage) (string, error) {
	c.applied.Add(1)
	return "Posted.", nil
}

func TestConnectorWritesUseWaitPreparedAndApplyOnce(t *testing.T) {
	cases := []struct {
		name           string
		tool           string
		args           string
		wantResult     string
		wantSentLedger bool
	}{
		{
			name:           "mail_send",
			tool:           mailwire.ToolSend,
			args:           `{"account_id":"acc1","to":[{"email":"someone@example.com"}],"subject":"Weekly notes","text":"See details"}`,
			wantResult:     "Mail sent to someone@example.com.",
			wantSentLedger: true,
		},
		{
			name:           "mail_move",
			tool:           mailwire.ToolMove,
			args:           mailMoveArgs,
			wantResult:     `{"mailbox":"Archive","uid":8,"uid_validity":3}`,
			wantSentLedger: false,
		},
		{
			name:           "connector_write",
			tool:           "sample_post",
			args:           `{"channel":"general","text":"hello team"}`,
			wantResult:     "Posted.",
			wantSentLedger: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestManager(t)
			ledger := newSentLedgerStore()
			h.store = ledger
			mailSend := &sendingMail{replyMail: *newReplyMail(t), id: "msg-1@example.com"}
			mailMove := &mockMailMove{Mail: mailSend}
			if tc.tool == mailwire.ToolMove {
				h.mail = mailMove
			} else {
				h.mail = mailSend
			}
			sample := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
			h.connectors = h.newConnectors(nil)
			h.registerConnectors()
			if err := h.addConnector(sample); err != nil {
				t.Fatal(err)
			}

			var capturedIX proto.Interaction
			var capturedOp approval.Operation
			preparedCalled := 0
			h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) {
				t.Fatal("blocking Ask was called instead of AskPrepared")
				return proto.Resolution{}, nil
			}
			h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
				preparedCalled++
				capturedIX = ix
				capturedOp = op
				return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
			}

			callCtx, cancelCall := context.WithCancel(context.Background())
			res := h.callConnector(callCtx, asker{machine: "box", session: "conv1"}, tc.tool, json.RawMessage(tc.args))
			cancelCall() // original turn ended cleanly after 75s detach

			if preparedCalled != 1 {
				t.Fatalf("AskPrepared calls = %d, want 1", preparedCalled)
			}
			if res.IsError || len(res.Content) == 0 || res.Content[0].Text != approval.WaitingText {
				t.Fatalf("detached result = %+v, want non-error WaitingText", res)
			}
			if capturedIX.ToolName != tc.tool || capturedIX.MachineID != "box" || capturedIX.SessionID != "conv1" {
				t.Fatalf("captured interaction = %+v", capturedIX)
			}
			if len(mailSend.sent) != 0 || mailMove.applied.Load() != 0 || sample.applied.Load() != 0 {
				t.Fatalf("write executed before approval: mail_send=%d mail_move=%d sample=%d",
					len(mailSend.sent), mailMove.applied.Load(), sample.applied.Load())
			}

			// Late owner confirmation after original turn context is already cancelled.
			allow := true
			text, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow})
			if err != nil {
				t.Fatalf("late Apply failed: %v", err)
			}
			if text != tc.wantResult {
				t.Fatalf("late Apply text = %q, want %q", text, tc.wantResult)
			}

			// Second Apply must be rejected (exactly-once execution).
			if _, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) {
				t.Fatalf("duplicate Apply err = %v, want ErrNotApplied", err)
			}

			switch tc.tool {
			case mailwire.ToolSend:
				if len(mailSend.sent) != 1 {
					t.Fatalf("mail_send executions = %d, want 1", len(mailSend.sent))
				}
			case mailwire.ToolMove:
				if mailMove.applied.Load() != 1 {
					t.Fatalf("mail_move executions = %d, want 1", mailMove.applied.Load())
				}
			default:
				if sample.applied.Load() != 1 {
					t.Fatalf("sample_post executions = %d, want 1", sample.applied.Load())
				}
			}

			rows := ledger.all()
			if tc.wantSentLedger {
				if len(rows) != 1 {
					t.Fatalf("sent_as_user rows = %d, want 1", len(rows))
				}
				origin := objectOf(t, rows[0].Origin)
				through := objectOf(t, rows[0].LetThrough)
				if origin["machine_id"] != "box" || origin["session_id"] != "conv1" {
					t.Fatalf("sent origin = %v, want box/conv1", origin)
				}
				if through["kind"] != "card" || through["interaction_id"] != capturedIX.ID {
					t.Fatalf("sent through = %v, want card %q", through, capturedIX.ID)
				}
			} else if len(rows) != 0 {
				t.Fatalf("unexpected sent_as_user rows for %s: %+v", tc.tool, rows)
			}
		})
	}
}

func TestConnectorPreparedApplyRechecksGateStatusAndPrivacy(t *testing.T) {
	t.Run("connector disabled before late approval blocks execution", func(t *testing.T) {
		h := newTestManager(t)
		sample := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h.connectors = h.newConnectors(nil)
		if err := h.addConnector(sample); err != nil {
			t.Fatal(err)
		}
		var capturedOp approval.Operation
		h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			capturedOp = op
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		res := h.callConnector(context.Background(), asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(`{"text":"hello"}`))
		if res.IsError || res.Content[0].Text != approval.WaitingText {
			t.Fatalf("unexpected detached result: %+v", res)
		}
		// Connector is switched off while card is waiting.
		h.connectors.SetEnabled("sample", false)

		allow := true
		if _, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("Apply after disabling connector err = %v, want ErrNotApplied", err)
		}
		if sample.applied.Load() != 0 {
			t.Fatalf("write executed despite disabled connector: %d", sample.applied.Load())
		}
	})

	t.Run("connector unavailable before late approval blocks execution", func(t *testing.T) {
		h := newTestManager(t)
		sample := &toggleStatusConnector{status: connector.Status{State: connector.StateOK}}
		h.connectors = h.newConnectors(nil)
		if err := h.addConnector(sample); err != nil {
			t.Fatal(err)
		}
		var capturedOp approval.Operation
		h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			capturedOp = op
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		res := h.callConnector(context.Background(), asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(`{"text":"hello"}`))
		if res.IsError || res.Content[0].Text != approval.WaitingText {
			t.Fatalf("unexpected detached result: %+v", res)
		}
		sample.setStatus(connector.Status{State: connector.StateNotSignedIn, Error: "signed out"})

		allow := true
		if _, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("Apply when connector unavailable err = %v, want ErrNotApplied", err)
		}
		if sample.applied.Load() != 0 {
			t.Fatalf("write executed while connector unavailable: %d", sample.applied.Load())
		}
	})

	t.Run("privacy-flagged card refuses remembered approval", func(t *testing.T) {
		h, gh := chatRuleManager(t, []connector.Rule{
			{Connector: "github", Action: "github_comment", Decision: connector.Allow},
		}, &memRuleStore{})
		h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodOutboundPrivacy {
				t.Fatalf("unexpected assistant call %q", method)
			}
			out, _ := json.Marshal(assistantwire.OutboundPrivacyResult{Clear: false})
			return out, nil
		}
		var capturedIX proto.Interaction
		var capturedOp approval.Operation
		h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
			capturedIX = ix
			capturedOp = op
			return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
		}
		res := h.callConnector(context.Background(), asker{machine: "box", session: "conv1"}, "github_comment",
			json.RawMessage(`{"repo":"example-org/example-repo","number":12,"body":"personal info"}`))
		if res.IsError || res.Content[0].Text != approval.WaitingText {
			t.Fatalf("unexpected detached result: %+v", res)
		}
		if !capturedIX.Private || !capturedIX.OutwardWrite || capturedIX.DecisionClass != proto.DecisionOutward {
			t.Fatalf("privacy card flags = %+v", capturedIX)
		}
		allow := true
		if _, err := capturedOp.Apply(context.Background(), proto.Resolution{Allow: &allow, Remembered: true}); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("remembered approval on privacy card err = %v, want ErrNotApplied", err)
		}
		if gh.done() != 0 {
			t.Fatalf("privacy-flagged write ran on remembered approval: %d", gh.done())
		}
	})
}

func TestConnectorPreparedClubFollowUpGrantedOnLateApproval(t *testing.T) {
	ctx := context.Background()
	st := &memRuleStore{}
	h, _ := chatRuleManager(t, nil, st)
	club := &chatClub{}
	if err := h.addConnector(club); err != nil {
		t.Fatal(err)
	}
	var capturedIX proto.Interaction
	var capturedOp approval.Operation
	h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		capturedIX = ix
		capturedOp = op
		return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
	}
	sendArgs := `{"session_key":"agent:cue:acc_1:sess_1","text":"first turn"}`
	res := h.callConnector(ctx, asker{machine: "box", session: "conv1"}, "club_agent_send", json.RawMessage(sendArgs))
	if res.IsError || res.Content[0].Text != approval.WaitingText {
		t.Fatalf("detached club_agent_send = %+v", res)
	}
	if capturedIX.AlwaysLabel == "" || capturedIX.AlwaysHonored == nil || !*capturedIX.AlwaysHonored {
		t.Fatalf("expected AlwaysLabel/AlwaysHonored on club card: %+v", capturedIX)
	}
	allow := true
	text, err := capturedOp.Apply(ctx, proto.Resolution{Allow: &allow, Always: true})
	if err != nil || text != "done" {
		t.Fatalf("late club_agent_send Apply = %q, %v", text, err)
	}
	rules, err := h.chatRules(ctx)
	if err != nil || len(rules) != 1 || rules[0].ID() != "club:session:agent:cue:acc_1:sess_1" {
		t.Fatalf("club follow-up rule not granted on late Always approval: %+v, %v", rules, err)
	}
}
