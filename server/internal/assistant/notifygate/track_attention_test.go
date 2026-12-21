package notifygate

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A push from a capped track's conversation that is no card is held to the track's push_cap: a louder level becomes
// the cap, a level ("" included) that is already as quiet keeps it. A card keeps its level, and so does a push with
// no conversation, from the assistant's own space, from a conversation whose space cannot be told or from a space
// the registry does not know. An archived track's cap still holds its conversations while another track caps.
func TestCapPushHoldsATracksPushesToItsCap(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	h.track("quiet", assistantwire.LevelP1, false, "quiet-chat")
	h.track("silent", assistantwire.LevelP2, false, "silent-chat")
	h.track("loud", assistantwire.LevelP0, false, "loud-chat")
	h.track("old", assistantwire.LevelP2, true, "old-chat")
	h.spaces["main-chat"] = ""
	h.spaces["stray-chat"] = "nowhere"
	h.spaces["lost-chat"], h.spaceUnknown["lost-chat"] = "silent", true // a guess that is not to be trusted
	g := h.gate()

	if !g.AnyTrackCapped(ctx) {
		t.Fatal("AnyTrackCapped = false with quiet and silent capped")
	}
	for _, c := range []struct {
		name  string
		n     assistantwire.Notification
		want  string
		asked []string
	}{
		{"P0 under a P1 cap", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "quiet-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP1, []string{"quiet-chat"}},
		{"no level under a P1 cap", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "quiet-chat"}, "", []string{"quiet-chat"}},
		{"P2 under a P1 cap", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "quiet-chat", Level: assistantwire.LevelP2}, assistantwire.LevelP2, []string{"quiet-chat"}},
		{"no level under a P2 cap", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "silent-chat"}, assistantwire.LevelP2, []string{"silent-chat"}},
		{"a finished turn under a P2 cap", assistantwire.Notification{Kind: assistantwire.NotifyDone, SessionID: "silent-chat"}, "", []string{"silent-chat"}},
		{"P0 under a P0 cap", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "loud-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, []string{"loud-chat"}},
		{"an archived track", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "old-chat", Level: assistantwire.LevelP1}, assistantwire.LevelP2, []string{"old-chat"}},
		{"the assistant's own space", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "main-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, []string{"main-chat"}},
		{"a space no track has", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "stray-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, []string{"stray-chat"}},
		{"a space that cannot be told", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "lost-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, []string{"lost-chat"}},
		{"no conversation", assistantwire.Notification{Kind: assistantwire.NotifyPush, Level: assistantwire.LevelP0}, assistantwire.LevelP0, nil},
		{"a question card", assistantwire.Notification{Kind: assistantwire.NotifyInput, SessionID: "silent-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, nil},
		{"a decision card", assistantwire.Notification{Kind: assistantwire.NotifyDecide, SessionID: "silent-chat", Level: assistantwire.LevelP0}, assistantwire.LevelP0, nil},
		{"an interaction", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "silent-chat", Level: assistantwire.LevelP0, Interaction: &proto.Interaction{ID: "ix-1"}}, assistantwire.LevelP0, nil},
		{"a to-do", assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "silent-chat", Level: assistantwire.LevelP0, Todo: &assistantwire.NotifyTodo{ID: "t1"}}, assistantwire.LevelP0, nil},
	} {
		n := c.n
		g.CapPush(ctx, &n)
		want := c.n
		want.Level = c.want
		if !reflect.DeepEqual(n, want) {
			t.Errorf("%s: CapPush = %+v, want %+v", c.name, n, want)
		}
		if asked := h.asked(); !slices.Equal(asked, c.asked) {
			t.Errorf("%s: spaces asked for %v, want %v", c.name, asked, c.asked)
		}
	}
}

// With no track capped below P0 (none, a P0 cap, or a capped track that is archived), nothing is looked up and no
// push changes.
func TestCapPushLooksNothingUpWithNoTrackCapped(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	g := h.gate()
	push := assistantwire.Notification{Kind: assistantwire.NotifyPush, SessionID: "loud-chat", Level: assistantwire.LevelP0}
	for _, step := range []struct {
		name               string
		slug, cap, session string
		archived           bool
	}{
		{name: "no track"},
		{"a P0 cap", "loud", assistantwire.LevelP0, "loud-chat", false},
		{"an archived P2 cap", "old", assistantwire.LevelP2, "old-chat", true},
	} {
		if step.slug != "" {
			h.track(step.slug, step.cap, step.archived, step.session)
		}
		if g.AnyTrackCapped(ctx) {
			t.Errorf("%s: AnyTrackCapped = true", step.name)
		}
		n := push
		g.CapPush(ctx, &n)
		if !reflect.DeepEqual(n, push) {
			t.Errorf("%s: CapPush = %+v, want it unchanged", step.name, n)
		}
		if asked := h.asked(); asked != nil {
			t.Errorf("%s: spaces asked for %v, want none", step.name, asked)
		}
	}
}
