// Package attachments is how the pictures and files the user gave the assistant reach an agent (#2437): which paths
// the assistant may name as attachments (the conversation's pictures, the node's uploads, or a path a message of the
// user's carries; never any other file on the computer), the paths a text names that count too, and the hand-off
// itself: the same paths on the same computer, copies read with file.chunk and uploaded into the agent's
// uploads/terminal on another one, with the text naming the copies and what could not come. It moved out of the root
// package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package attachments

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the attachments take from the rest of the assistant: the platform's base (the user's language, a
// device call and the log), and what they ask of the other parts in their own words (docs/server/architecture.md
// "The assistant root package"). The root's file_transfer.go implements it.
type Host interface {
	platform.Base

	// Machine is the computer id names as the fleet lists it: its home and the node's data directory ("" when it has
	// not said; the rules then take <home>/.persona); ok is false when there is none.
	Machine(id string) (home, dataDir string, ok bool)
	// SameMachine says whether a and b name one computer.
	SameMachine(a string, b string) bool
	// UploadBytesInto saves data as a file called name on machine, in the node's dest ("terminal": uploads/terminal/
	// <date>/, swept after 7 days), and says where the node wrote it.
	UploadBytesInto(ctx context.Context, machine string, name string, data []byte, dest string) (string, error)
}

// Component is the attachments. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the attachments on h.
func New(h Host) *Component { return &Component{host: h} }
