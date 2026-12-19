package extmgr

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// Feishu's kicks ask for the chats; an explicit kick in the same burst still asks for every regular source.
func TestInboxKickRounds(t *testing.T) {
	h := newTestManager(t)
	h.kickLarkChats()
	<-h.inbox.kick
	if r, only := h.inbox.kickedRound(); r != roundChats || len(only) != 0 {
		t.Fatalf("Feishu kick: round %d, connectors %v", r, only)
	}
	h.kickLarkChats()
	h.kickInbox()
	h.kickLarkChats()
	<-h.inbox.kick
	select {
	case <-h.inbox.kick:
		t.Fatal("three kicks in a burst signalled twice")
	default:
	}
	if r, only := h.inbox.kickedRound(); r != roundPoll || len(only) != 0 {
		t.Fatalf("Feishu and explicit kicks: round %d, connectors %v", r, only)
	}
	h.kickLarkChats()
	<-h.inbox.kick
	if r, only := h.inbox.kickedRound(); r != roundChats || len(only) != 0 {
		t.Fatalf("after a wide round, a Feishu kick: round %d, connectors %v", r, only)
	}
}

func TestInboxConnectorCollectionRounds(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kick       func(*testing.T, *Manager)
		wait       time.Duration
		wantRound  string
		wantSecond int32
	}{
		{
			name: "SingleConnector",
			kick: func(_ *testing.T, h *Manager) {
				h.connectorChanged("example", connector.ScopeInbox)
			},
			wait:      3 * inboxDebounce,
			wantRound: assistantwire.RoundPoll,
		},
		{
			name: "CoalescedConnectors",
			kick: func(_ *testing.T, h *Manager) {
				h.connectorChanged("example", connector.ScopeInbox)
				synctest.Wait() // the first kick is already waiting in the debounce
				h.connectorChanged("examplechat", connector.ScopeInbox)
				h.connectorChanged("example", connector.ScopeInbox)
			},
			wait:       3 * inboxDebounce,
			wantRound:  assistantwire.RoundPoll,
			wantSecond: 1,
		},
		{
			name: "ExplicitKick",
			kick: func(t *testing.T, h *Manager) {
				h.connectorChanged("example", connector.ScopeInbox)
				_, handled, err := h.inboxAppCall(t.Context(), assistantwire.AppCall{AppID: assistantwire.AppInbox, Method: assistantwire.InboxKick})
				if !handled || err != nil {
					t.Fatalf("explicit kick: handled = %v, err = %v", handled, err)
				}
			},
			wait:       3 * inboxDebounce,
			wantRound:  assistantwire.RoundPoll,
			wantSecond: 1,
		},
		{
			name: "ConnectorSettings",
			kick: func(t *testing.T, h *Manager) {
				if err := h.setConnectorOptions(t.Context(), "example", json.RawMessage(`{"label":"updated"}`)); err != nil {
					t.Fatal(err)
				}
				h.connectorChanged("example", connector.ScopeInbox)
			},
			wait:       3 * inboxDebounce,
			wantRound:  assistantwire.RoundPoll,
			wantSecond: 1,
		},
		{
			name:       "PeriodicPoll",
			wait:       2*time.Minute + time.Second,
			wantRound:  assistantwire.RoundPoll,
			wantSecond: 1,
		},
		{
			name: "FullRoundOwed",
			kick: func(_ *testing.T, h *Manager) {
				h.inbox.owed.Store(true)
				h.connectorChanged("example", connector.ScopeInbox)
			},
			wait:       3 * inboxDebounce,
			wantRound:  assistantwire.RoundFull,
			wantSecond: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newTestManager(t)
				h.connectors = connector.NewRegistry(nil)
				first := &settingsTestConnector{id: "example"}
				second := &groupingConnector{}
				for _, c := range []connector.Connector{first, second} {
					if err := h.addConnector(c); err != nil {
						t.Fatal(err)
					}
				}
				a := withAssistant(h)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				go h.inboxLoop(ctx)
				synctest.Wait()
				if tc.kick != nil {
					tc.kick(t, h)
				}
				<-time.After(tc.wait) // advance the fake clock past any queued round
				synctest.Wait()

				if aCount, bCount := first.collects, second.collect.Load(); aCount != 1 || bCount != tc.wantSecond {
					t.Fatalf("connector collections: got (%d, %d), want (1, %d)", aCount, bCount, tc.wantSecond)
				}
				rounds := a.got(assistantwire.MethodInboxCollected)
				if len(rounds) != 1 {
					t.Fatalf("got %d rounds, want 1", len(rounds))
				}
				var r assistantwire.InboxRound
				if err := json.Unmarshal(rounds[0], &r); err != nil {
					t.Fatal(err)
				}
				_, hasFirst := sourceIn(r, first.ID())
				_, hasSecond := sourceIn(r, second.ID())
				if r.Round != tc.wantRound || len(r.Names) != 2 || r.Names[first.ID()] == "" || r.Names[second.ID()] == "" ||
					!hasFirst || hasSecond != (tc.wantSecond == 1) {
					t.Fatalf("unexpected round delivered to assistant: %+v", r)
				}
			})
		})
	}
}
