package aside

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The side chats' test hooks (#7891): what only the root's tests take of the component, because those tests still
// open side chats through the whole Service (its origin book, its sessions, its tools and the fake hub's sends). Each
// goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// SideQuestion is POST .../aside's body, which a root test opens a side chat with.
type SideQuestion = asideRequest

// SideChatOpened is POST .../aside's answer, which a root test reads.
type SideChatOpened = asideResult

// OpenSideChat opens a side chat of conversation id on machine as POST .../aside does after its role and body checks,
// which a root test calls directly.
func (c *Component) OpenSideChat(ctx context.Context, machine, id string, in SideQuestion, lang i18n.Lang) (SideChatOpened, error) {
	return c.openAside(ctx, machine, id, in, lang)
}

// SideChatRefusal is the HTTP status and code a refusal of OpenSideChat goes out with; 0 and "" for an error that is
// none.
func SideChatRefusal(err error) (status int, code string) {
	var ae *asideError
	if errors.As(err, &ae) {
		return ae.status, ae.code
	}
	return 0, ""
}

// AnnounceSideChats stands in for the nodes' announcement (nodeproto.AssistantAside) in a root test: announced answers
// whether machine's node makes side chats, instead of the Host's NodeAnnounced. Set it before the component is used
// concurrently.
func (c *Component) AnnounceSideChats(announced func(machine string) bool) {
	c.asideAnnounced = announced
}
