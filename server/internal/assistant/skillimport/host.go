// Package skillimport is the skill import (docs/operations/hub-update.md "Web skill ZIP installation"): a skill ZIP the
// web app uploads (POST /api/v1/skills/import) or the assistant's MCP tool skill_import names is previewed, installed,
// cancelled, undone or looked up on the assistant's computer through its node (skills.import), always in the
// assistant's own directory there, which the manager derives and a caller never names. From the tool, an install or an
// undo waits for the user's approval on a card first. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package skillimport

import (
	"context"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the skill import takes from the rest of the assistant: the platform's base (the user's language, a
// computer as the hub lists it and a device call), and what it asks of the other parts in its own words
// (docs/server/architecture.md "The assistant root package"). The root's skillimport_wire.go implements it.
type Host interface {
	platform.Base

	// Ask puts ix up as a card and waits for its answer; when ctx ends first the card is withdrawn.
	Ask(ctx context.Context, ix proto.Interaction) (proto.Resolution, error)
	// AssistantMachine is the computer the assistant's settings name; "" when none is set.
	AssistantMachine(ctx context.Context) string
	// MissingAssistantMachine is the error a request gets when the assistant has no computer to use: one awaiting
	// confirmation, or none.
	MissingAssistantMachine(ctx context.Context) error
	// AssistantCwd is the assistant's directory on d, or "" while d has not reported its home.
	AssistantCwd(d assistantwire.Device) string
	// AssistantRel is the assistant's directory on a computer, relative to its home: where the node imports a skill.
	AssistantRel() string
	// AssistantID is the manager this assistant is (Options.ID): "" or assistantwire.AssistantID for the built-in one.
	AssistantID() string
	// SettingsChange is the lock every change of the settings holds. An import holds it from reading its target again
	// to the node's answer, so the assistant's computer cannot change in between.
	SettingsChange() sync.Locker
}

// Component is the skill import. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the skill import on h.
func New(h Host) *Component { return &Component{host: h} }
