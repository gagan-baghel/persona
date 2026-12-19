//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The owner's words reach their queue from both hooks (rules: ownerwords/source), a conversation's leaving with it.
func TestTheOwnersWordsReachTheirQueue(t *testing.T) {
	now, ctx, f := time.Now().UTC().Truncate(time.Second), context.Background(), newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Main: "main"}
	f.setSessions("server", proto.Session{SessionID: "main", Title: "Main", Assistant: true, Rev: 1, UpdatedAt: now})
	st := struct {
		*memStore
		*ownerwordstest.Store
	}{&memStore{}, &ownerwordstest.Store{}}
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)}))
	s.searchIndex().UseIndexFakes((&chatFeed{items: map[string][]proto.Item{"main": {msg(1, "user", "Book the dentist.", func(it *proto.Item) { it.TS = now })}}, history: map[string]string{}}).fetch, newMemSearch())
	s.searchIndex().SweepIndex(ctx) // before the fleet below, which would hide the fake hub's main conversation
	s.devs = newFleetDevs()
	s.devs.(*fleetDevs).add("mbp", "MacBook").sessions = []proto.Session{{MachineID: "mbp", SessionID: "a-1", Title: "Fix the login", Cwd: "/w", SlotName: "fix-login", SpaceKind: "herdr", TabID: "t1"}}
	s.noteOwnerAgentInput(SessionRef{MachineID: "mbp", SessionID: "a-1"}, " Make the button obvious. ", assistantwire.OwnerInputApp, "c-9", now)
	if s.waitWorkEvents(); len(testEvents(s)) != 1 || testEvents(s)[0].Kind != source.OwnerInputEvent || testEvents(s)[0].SessionID != "a-1" || !testEvents(s)[0].At.Equal(now) ||
		source.OwnerInputText(testEvents(s)[0].Detail) != "Make the button obvious." || ownerwords.OwnerInputClientMsgID(testEvents(s)[0].Detail) != "c-9" || len(st.Rows()) != 2 ||
		st.Rows()[0].ItemID != "i1#0" || st.Rows()[0].Text != "Book the dentist." || st.Rows()[1].ItemID != "c-9" || st.Rows()[1].TabTitle != "fix-login" || st.Rows()[1].Directory != "/w" || st.Rows()[1].ConversationTitle != "Fix the login" {
		t.Fatalf("the record holds %+v and the queue %+v, want the conversation's line and the app send", testEvents(s), st.Rows())
	}
	if err := s.finishDeletedConversation(ctx, "server", "main"); err != nil || len(st.Rows()) != 1 || st.Rows()[0].ItemID != "c-9" {
		t.Fatalf("after the conversation was deleted the queue holds %+v (%v)", st.Rows(), err)
	}
}
