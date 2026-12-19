package views

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// viewEventHub is the root's fake hub that hands the test each assistant_view message the apps are sent, with the
// card store. Its ConversationEvent is the root's (Service.conversationEvent, broadcastEvent): the event as JSON to the
// hub's Broadcast, for a conversation that was not deleted (none is here).
type viewEventHub struct {
	*fakeHub
	store platform.Store
	views chan wire.AssistantView
}

func (f *viewEventHub) Store() platform.Store { return f.store }

func (f *viewEventHub) ConversationEvent(ctx context.Context, _ string, ev any) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f.Broadcast(ctx, raw)
}

func (f *viewEventHub) Broadcast(ctx context.Context, message json.RawMessage) {
	var event struct {
		Type string             `json:"type"`
		View wire.AssistantView `json:"view"`
	}
	if json.Unmarshal(message, &event) == nil && event.Type == "assistant_view" {
		select {
		case f.views <- event.View:
		default:
		}
	}
}

func TestViewNotificationsCoalesceLatestVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // the second ViewChanged gathers changes for passes on the bubble's clock
		f := newFakeHub().withMachine()
		hub := &viewEventHub{fakeHub: f, store: &fakeViewsStore{}, views: make(chan wire.AssistantView, 4)}
		s := New(hub)
		for _, version := range []int64{1, 3, 2} {
			s.ViewChanged(wire.AssistantView{ID: "view_example", Conversation: "conversation-a", Version: version})
		}
		select {
		case v := <-hub.views:
			if v.Version != 3 || v.Conversation != "conversation-a" {
				t.Fatalf("event %+v", v)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("coalesced event timed out")
		}
		if viewEventsWaiting(s) != 0 {
			t.Fatal("event left queued")
		}
	})
}
