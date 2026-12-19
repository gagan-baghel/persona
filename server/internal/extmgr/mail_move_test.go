package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const mailMoveArgs = `{"account_id":"acc1","mailbox":"INBOX","uid":7,"uid_validity":2,"to":"archive"}`
const mailMoveSummary = `Move an email in "me@example.com" from "INBOX" to "Archive"`

const mailBatchMoveArgs = `{"account_id":"acc1","mailbox":"INBOX","uids":[7,9],"uid_validity":2,"to":"archive"}`
const mailBatchMoveSummary = `Move 2 emails in "me@example.com" from "INBOX" to "Archive"
- "Alice <alice@example.com>" — "Invoice"
- "bob@example.com" — "Weekly report"`

type mockMailMove struct {
	Mail
	applied atomic.Int32
}

func (m *mockMailMove) PrepareMove(_ context.Context, args json.RawMessage) (string, mailwire.PreparedMove, error) {
	switch string(args) {
	case mailMoveArgs:
		return mailMoveSummary, func(context.Context) (mailwire.MoveOutcome, error) {
			m.applied.Add(1)
			return mailwire.MoveOutcome{Single: &mailwire.MoveResult{Mailbox: "Archive", UID: 8, UIDValidity: 3}}, nil
		}, nil
	case mailBatchMoveArgs:
		return mailBatchMoveSummary, func(context.Context) (mailwire.MoveOutcome, error) {
			m.applied.Add(1)
			return mailwire.MoveOutcome{Batch: &mailwire.BatchMoveResult{
				Mailbox: "Archive",
				Total:   2,
				Moved:   2,
				Results: []mailwire.BatchMoveItem{
					{UID: 7, Status: mailwire.BatchMoveMoved, DestUID: 11, DestUIDValidity: 3},
					{UID: 9, Status: mailwire.BatchMoveMoved, DestUID: 12, DestUIDValidity: 3},
				},
			}}, nil
		}, nil
	default:
		panic("move arguments changed before preparing the approval: " + string(args))
	}
}

func TestMailMoveRequiresApproval(t *testing.T) {
	for _, mode := range []struct {
		name    string
		args    string
		summary string
		want    string
	}{
		{
			name:    "single",
			args:    mailMoveArgs,
			summary: mailMoveSummary,
			want:    `{"mailbox":"Archive","uid":8,"uid_validity":3}`,
		},
		{
			name:    "batch",
			args:    mailBatchMoveArgs,
			summary: mailBatchMoveSummary,
			want:    `{"mailbox":"Archive","total":2,"moved":2,"missing":0,"failed":0,"partial":0,"unknown":0,"skipped":0,"results":[{"uid":7,"status":"moved","dest_uid":11,"dest_uid_validity":3},{"uid":9,"status":"moved","dest_uid":12,"dest_uid_validity":3}]}`,
		},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				assistant bool
				allow     bool
				cancel    bool
			}{
				{"agent denied", false, false, false},
				{"assistant approved", true, true, false},
				{"agent approved", false, true, false},
				{"assistant canceled with a late approval", true, true, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					h := newTestManager(t)
					mail := &mockMailMove{Mail: testMail(t)}
					h.mail = mail
					ledger := newSentLedgerStore()
					h.store = ledger
					h.connectors = h.newConnectors([]connector.Rule{{Connector: "mail", Action: "*", Decision: connector.Allow}})
					h.registerConnectors()
					card := make(chan proto.Interaction, 2)
					answer := make(chan struct{})
					h.opts.Ask = func(ctx context.Context, ix proto.Interaction) (proto.Resolution, error) {
						card <- ix
						select {
						case <-answer:
						case <-ctx.Done():
							// A late allow must not execute a write for the canceled call.
						}
						return proto.Resolution{Allow: &tc.allow}, nil
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					args := json.RawMessage(mode.args)
					done := make(chan proto.ToolResult, 1)
					go func() {
						res, handled := h.CallTool(ctx, "box", "conv1", mailwire.ToolMove, args, tc.assistant)
						if !handled {
							t.Error("mail_move was not registered for this caller")
						}
						done <- res
					}()
					select {
					case ix := <-card:
						if ix.ToolName != mailwire.ToolMove || ix.Summary != mode.summary || !bytes.Equal(ix.ToolInput, args) || ix.SessionID != "conv1" {
							t.Fatalf("approval card = %+v", ix)
						}
					case res := <-done:
						t.Fatalf("move returned without asking: %+v", res)
					case <-ctx.Done():
						t.Fatal("approval card did not appear")
					}
					if n := mail.applied.Load(); n != 0 {
						t.Fatalf("waiting for approval applied %d moves", n)
					}
					if tc.cancel {
						cancel()
					}
					close(answer)
					select {
					case res := <-done:
						if tc.allow && !tc.cancel {
							if res.IsError || mail.applied.Load() != 1 || res.Content[0].Text != mode.want {
								t.Fatalf("approved: result = %+v, moves = %d", res, mail.applied.Load())
							}
						} else if !res.IsError || mail.applied.Load() != 0 {
							t.Fatalf("no approval: result = %+v, moves = %d", res, mail.applied.Load())
						}
					case <-time.After(5 * time.Second):
						t.Fatal("move did not return after the card was answered")
					}
					if len(card) != 0 {
						t.Fatalf("expected exactly one approval card, got extra %d", len(card))
					}
					if rows := ledger.all(); len(rows) != 0 {
						t.Fatalf("move was recorded as a send: %+v", rows)
					}
				})
			}
		})
	}
}

func TestMailMoveRejectsUngatedCalls(t *testing.T) {
	for _, raw := range []string{mailMoveArgs, mailBatchMoveArgs} {
		h := newTestManager(t)
		mail := &mockMailMove{Mail: testMail(t)}
		h.mail = mail
		h.connectors = h.newConnectors(nil)
		h.registerConnectors()
		ctx := context.Background()
		args := json.RawMessage(raw)
		if res := h.connectors.Run(ctx, mailwire.ToolMove, args); !res.IsError || mail.applied.Load() != 0 {
			t.Fatalf("ungated registry call = %+v, moves = %d", res, mail.applied.Load())
		}
		if _, err := (mailFixture{h: h}).DoRef(ctx, mailwire.ToolMove, args); err == nil || mail.applied.Load() != 0 {
			t.Fatalf("ungated connector call: err = %v, moves = %d", err, mail.applied.Load())
		}
		if _, ok, err := (mailFixture{h: h}).CallJSON(ctx, mailwire.ToolMove, args); ok || err != nil {
			t.Fatalf("mail move exposed as a JSON read: ok = %v, err = %v", ok, err)
		}
	}
}

func TestMailMoveHTTPRequiresAuthentication(t *testing.T) {
	h := newTestManager(t)
	h.mail = testMail(t)
	handler := h.routes()
	for _, path := range []string{
		"/api/v1/mail/messages/acc1/0/move",
		"/api/v1/mail/messages/acc1/move",
	} {
		for _, tc := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized},
			{"invalid", http.StatusUnauthorized},
			{h.cfg.Token, http.StatusBadRequest},
		} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("%s HTTP %d %s, want %d", path, rec.Code, rec.Body, tc.status)
			}
		}
	}
}
