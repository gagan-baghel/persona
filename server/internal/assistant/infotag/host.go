// Package infotag tags the assistant's conversations with the information categories they carry (#13246,
// docs/assistant/health.md "Information categories"): a conversation's categories (its track's default categories and
// what was tagged since, which only the user takes away), the tagging of each turn after it ends by the info.tag use,
// with the answers kept and the failures capped (infotagcap), the wait a send settles (infotagwait), and the tagging of
// a text on its way out. It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported names.
//
//persona:layer application
package infotag

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
	"github.com/nwverse/persona/server/internal/assistant/infotagwait"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the tagging takes from the rest of the assistant: the platform's base, a session as the apps get it
// (SessionLookup's DecoratedSession, for the turn it reads), and what it asks of the other parts in its own words
// (docs/server/architecture.md "The assistant root package"). The root's infotag_wire.go implements it.
type Host interface {
	platform.Base
	platform.SessionLookup

	// Answers is the tagging's answers, kept by the text, the focus and the model, and its failure book per
	// conversation (infotagcap). The Service keeps it, under its own lock.
	Answers() *infotagcap.Cache
	// Categories are the information categories the manager knows, in order, and the version of that list, which a
	// kept answer is keyed by.
	Categories() (known []string, version int)
	// ConversationSpace is the track (space) of conversation sid, "" for the main space, and whether it could be told.
	ConversationSpace(ctx context.Context, sid string) (space string, known bool)
	// Models is the assistant's models: the info.tag use's model and its fingerprint.
	Models() *models.Component
	// TrackFloor is what everything from track space carries at least: its default categories (none for the main
	// space), and whether the registry knows the track (one it does not is taken for sensitive).
	TrackFloor(ctx context.Context, space string) (floor []string, registered bool)
	// TrackFocus is what track space's tagging looks for especially: its default categories and its effective
	// tag_focus (#13472). ok is false for the main space and a track the registry does not know.
	TrackFocus(ctx context.Context, space string) (defaults, tagFocus []string, ok bool)
	// Waiting is the conversations whose latest turn waits to be tagged (infotagwait), which a send settles too. The
	// Service keeps it.
	Waiting() *infotagwait.Book
}

// Component is the information tagging. It holds no state of its own (the answers and the waits are the Service's,
// handed over by the Host), so the root makes one on each use.
type Component struct {
	host Host
}

// New is the information tagging on h.
func New(h Host) *Component { return &Component{host: h} }
