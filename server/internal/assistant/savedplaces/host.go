// Package savedplaces is the user's saved places (docs/apple/phone-tools.md "Saved places", #1598): the places the user
// names (home, the office) with their coordinates and reminder radius, kept in the manager's settings, the routes under
// /api/v1/assistant/places that the app adds, changes and deletes them with, and the list_places and save_place tools
// the assistant reads and saves them with. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package savedplaces

import (
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the saved places take from the rest of the assistant: the platform's base (its store keeps the places)
// and its routes (docs/server/architecture.md "The assistant root package"). The root's savedplaces_wire.go implements
// it.
type Host interface {
	platform.Base
	platform.Routes
}

// Component is the saved places. Its one state is the book that lets one change at a time read, change and write
// them, which the assistant holds across its uses, so the root makes one on each use.
type Component struct {
	host Host
	book *Book
}

// New is the saved places on h, changing them one at a time under book.
func New(h Host, book *Book) *Component { return &Component{host: h, book: book} }
