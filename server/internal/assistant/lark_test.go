//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// The outbound channel port is the lark module's layer in a build with the module and larkhost.None without it: a
// bot switched off, whose status reads without an error, that is never ready and refuses a post with ErrNoChannel.
func TestChatPortFollowsTheLarkModule(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t, newFakeHub())
	_, none := s.chat().(larkhost.None)
	if none == larkhost.InBuild(moduleswitch.Set{}) {
		t.Fatalf("port %T with the module in the build: %v", s.chat(), larkhost.InBuild(moduleswitch.Set{}))
	}
	if !none {
		return
	}
	if st, err := s.chat().Status(ctx); err != nil || st.Ready || st.Enabled {
		t.Fatalf("status %+v %v", st, err)
	}
	if _, ready := s.chat().Features(ctx); ready {
		t.Fatal("ready without a channel")
	}
	if _, err := s.chat().Post(ctx, larkhost.Target{}, "", botcard.NewCard("", "", "x"), "x", ""); !errors.Is(err, larkhost.ErrNoChannel) {
		t.Fatalf("post %v", err)
	}
	s.chat().Note(ctx, larkhost.Target{}, "om_1", "x")
	s.chat().ThreadPost("todo_1", larkhost.ThreadEvent{Kind: larkhost.ThreadTodoDone})
}

// With the lark module switched off in the `modules` setting the manager started with, the outbound channel port is
// larkhost.None, as in a build without the module.
func TestChatPortFollowsTheSwitch(t *testing.T) {
	f := newFakeHub()
	st := &memStore{}
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), ModulesOff: []string{"lark"}}))
	if _, none := s.chat().(larkhost.None); !none {
		t.Fatalf("port %T with the lark module switched off", s.chat())
	}
}

// The Feishu chat is the lark module's (lark_chat.go): these tests reach it as the core does, through the port, and
// read its state as it is stored (the settings row botStateKey, in the shape below).

// chatCards are the cards in the chat's records.
func chatCards(s *Service) map[string]botCard {
	var cards map[string]botCard
	s.larkModule().Book(context.Background(), func(b assistantwire.ChatBook) { cards = b.Cards() })
	return cards
}

// botAnswer hands the owner's text message mid (replying to parent in the thread rooted at root, with action) to the
// chat and says whether the chat took it as the answer to a card: it did not go on into a conversation.
func botAnswer(t testing.TB, s *Service, f *fakeHub, mid, text, action, root, parent string) bool {
	t.Helper()
	before := len(sendOnces(f))
	feishuSay(t, s, f, nil, p2pText(mid, text, root, parent), action)
	return len(sendOnces(f)) == before
}
