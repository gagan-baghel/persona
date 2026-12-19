package schedule

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ownerTurnHost is what the owner-turn check asks the root: whether the user opened the conversation, the latest
// turn's items on the node, the sends the hub vouched for (sent: a client_msg_id's words; pictures: the ids of vouched
// pictures), a new conversation's first message, and what makes a call unattended. afterRead runs once the node
// answered, for a round or a handover that begins while the check reads the turn.
type ownerTurnHost struct {
	Host
	items                                     []proto.Item
	sent                                      map[string]string
	pictures                                  map[string]bool
	first                                     string
	opened                                    bool
	handedOver, guest, inbox, page, watchWake bool
	afterRead                                 func(*ownerTurnHost)
}

func (h *ownerTurnHost) Call(_ context.Context, _, method string, _ any, out any) error {
	if method != assistantwire.DeviceSessionItems {
		return nil
	}
	raw, err := json.Marshal(map[string]any{"items": h.items})
	if err == nil {
		err = json.Unmarshal(raw, out)
	}
	if h.afterRead != nil {
		h.afterRead(h)
	}
	return err
}

func (h *ownerTurnHost) UserOpened(context.Context, string) bool { return h.opened }
func (h *ownerTurnHost) HumanSentHas(_, id, text string, picture bool, _ string) bool {
	if picture {
		return h.pictures[id]
	}
	words, ok := h.sent[id]
	return ok && words == text
}
func (h *ownerTurnHost) HumanSentFirst(_, text, _ string) bool {
	return h.first != "" && text == h.first
}
func (h *ownerTurnHost) ActiveExternalWatchWake(string, string, time.Time) (assistantwire.ExternalWatchID, bool) {
	return "", h.watchWake
}
func (h *ownerTurnHost) HandedOver(string) bool                                        { return h.handedOver }
func (h *ownerTurnHost) IsInboxAgent(string) bool                                      { return h.inbox }
func (h *ownerTurnHost) IsInboxModelCall(context.Context, string, string, string) bool { return false }
func (h *ownerTurnHost) IsGuest(context.Context, string, string) bool                  { return h.guest }

type ownerTurnPages struct {
	PageRoutines
	owner *ownerTurnHost
}

func (pages ownerTurnPages) IsSession(context.Context, string) bool { return pages.owner.page }

const ownerTurnWords = "why did the build fail?"

// ownerItem is a user item of the latest turn: the owner's vouched words (send "c-words"), a vouched picture (send
// "c-pic") or a picture no send vouches for (send "c-other").
func ownerItem(id, kind, client string) proto.Item {
	it := proto.Item{ID: id, Role: "user", Kind: kind, ClientMsgID: client}
	if kind == proto.KindText {
		it.Text = ownerTurnWords
	}
	return it
}

func newOwnerTurnHost(items ...proto.Item) *ownerTurnHost {
	return &ownerTurnHost{items: items, opened: true, sent: map[string]string{"c-words": ownerTurnWords,
		"c-context": "<persona-context>\nThe owner's day so far.\n</persona-context>"},
		pictures: map[string]bool{"c-pic": true}, first: ownerTurnWords}
}

// checkOwnerTurn runs both entry points of the shared walk, each on a component build makes afresh: VerifiedOwnerTurn
// must say vouched, and VerifiedOwnerTurnTexts must give words, exactly as wanted, so the two never disagree on who
// sent a turn.
func checkOwnerTurn(t *testing.T, build func() *Component, vouched bool, words []string) {
	t.Helper()
	if got := build().VerifiedOwnerTurn(t.Context(), "mac", "chat-1"); got != vouched {
		t.Fatalf("VerifiedOwnerTurn = %v, want %v", got, vouched)
	}
	texts, ok := build().VerifiedOwnerTurnTexts(t.Context(), "mac", "chat-1")
	if ok != (len(words) > 0) || ok && !slices.Equal(texts, words) {
		t.Fatalf("VerifiedOwnerTurnTexts = %q, %v, want %q", texts, ok, words)
	}
}

// turnOf builds a component over a host with items as the latest turn.
func turnOf(items ...proto.Item) func() *Component {
	return func() *Component { return New(newOwnerTurnHost(items...)) }
}

// A turn the owner sent with pictures alone is the owner's turn (home_terminal_read reads for it) though it has no
// words a recurring task's consent could read; words, a first message of words alone and a context block alone are
// vouched as before (a first message with a picture is not: TestVerifiedOwnerTurnRefusals).
func TestVerifiedOwnerTurnWithoutWords(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []proto.Item
		words []string
	}{
		{"a picture alone", []proto.Item{ownerItem("u1", proto.KindImage, "c-pic")}, nil},
		{"two pictures", []proto.Item{ownerItem("u1#0", proto.KindImage, "c-pic"),
			ownerItem("u1#1", proto.KindImage, "c-pic")}, nil},
		{"words and a picture", []proto.Item{ownerItem("u1#0", proto.KindText, "c-words"),
			ownerItem("u1#1", proto.KindImage, "c-pic")}, []string{ownerTurnWords}},
		{"a new conversation's first message of words alone", []proto.Item{ownerItem("u1", proto.KindText, "")},
			[]string{ownerTurnWords}},
		{"a context block alone", []proto.Item{{ID: "u1", Role: "user", Kind: proto.KindText,
			ClientMsgID: "c-context", Text: "<persona-context>\nThe owner's day so far.\n</persona-context>"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) { checkOwnerTurn(t, turnOf(tc.items...), true, tc.words) })
	}
}

// A picture does not carry a turn past the checks words must pass: a picture no send vouches for, any item another
// session, an Agent, a wake, the hub or a schedule put in the turn, and a call while the conversation is not the
// owner's attended one (a round, a watch's wake, a handover, the inbox, a page routine, a guest, or one the user did
// not open, also when it begins while the turn is read) are refused by both entry points. So is a new conversation's
// first message with a picture, alone or with words in either order (Claude Code's line puts pictures first): the
// node gives that line no client_msg_id and the hub vouches only its words, so nothing vouches for the picture.
func TestVerifiedOwnerTurnRefusals(t *testing.T) {
	pic := func() proto.Item { return ownerItem("u1", proto.KindImage, "c-pic") }
	with := func(edit func(*proto.Item)) []proto.Item {
		it := pic()
		edit(&it)
		return []proto.Item{it}
	}
	words := ownerItem("u2", proto.KindText, "c-words")
	for _, tc := range []struct {
		name  string
		items []proto.Item
	}{
		{"a picture no send vouches for", []proto.Item{ownerItem("u1", proto.KindImage, "c-other")}},
		{"an A2A message", []proto.Item{pic(), {ID: "u2", Role: "user", Kind: proto.KindText, Text: ownerTurnWords,
			ClientMsgID: proto.A2ADeliveryPrefix + "1",
			Source:      &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "other"}}}},
		{"another session's message", []proto.Item{pic(), func() proto.Item { w := words; w.From = "other"; return w }()}},
		{"a picture from another session", with(func(it *proto.Item) { it.From = "other" })},
		{"an injected picture", with(func(it *proto.Item) {
			it.Injected = &proto.Injected{Kind: proto.InjectedSystem, Line: "x"}
		})},
		{"a wake-up", with(func(it *proto.Item) { it.Wake = true })},
		{"a task notice", with(func(it *proto.Item) { it.Task = &proto.TaskNote{Kind: "shell", Title: "make"} })},
		{"a queued first message", with(func(it *proto.Item) { it.Queued = true })},
		{"a scheduled round's prompt", []proto.Item{{ID: "u1", Role: "user", Kind: proto.KindText,
			Text: hubRunPrompt("k1", "")}, pic()}},
		{"a new conversation's first message of a picture alone", []proto.Item{ownerItem("u1", proto.KindImage, "")}},
		{"a new conversation's first message of a picture and words", []proto.Item{
			ownerItem("u1#0", proto.KindImage, ""), ownerItem("u1#1", proto.KindText, "")}},
		{"a new conversation's first message of words and a picture", []proto.Item{
			ownerItem("u1#0", proto.KindText, ""), ownerItem("u1#1", proto.KindImage, "")}},
	} {
		t.Run(tc.name, func(t *testing.T) { checkOwnerTurn(t, turnOf(tc.items...), false, nil) })
	}

	for _, tc := range []struct {
		name    string
		edit    func(*ownerTurnHost)
		prepare func(*Component)
	}{
		{"a round under way", nil, func(c *Component) { c.NoteRound("mac", "chat-1", "patrol", "", time.Now()) }},
		{"a clean round", nil, func(c *Component) { c.NoteCleanRound("chat-1", "patrol") }},
		{"a watch's wake", func(h *ownerTurnHost) { h.watchWake = true }, nil},
		{"handed over", func(h *ownerTurnHost) { h.handedOver = true }, nil},
		{"the inbox", func(h *ownerTurnHost) { h.inbox = true }, nil},
		{"a page routine", func(h *ownerTurnHost) { h.page = true }, nil},
		{"a guest", func(h *ownerTurnHost) { h.guest = true }, nil},
		{"not opened by the user", func(h *ownerTurnHost) { h.opened = false }, nil},
		{"handed over while the turn is read", func(h *ownerTurnHost) {
			h.afterRead = func(h *ownerTurnHost) { h.handedOver = true }
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, items := range [][]proto.Item{{pic()}, {words, pic()}} {
				checkOwnerTurn(t, func() *Component {
					h := newOwnerTurnHost(items...)
					if tc.edit != nil {
						tc.edit(h)
					}
					c := NewWithFeatures(h, nil, ownerTurnPages{owner: h}, nil)
					if tc.prepare != nil {
						tc.prepare(c)
					}
					return c
				}, false, nil)
			}
		})
	}
}
