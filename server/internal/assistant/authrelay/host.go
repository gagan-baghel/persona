// Package authrelay is the auth relay's check and hand-over (docs/operations/auth-relay.md): before an authorization
// link one of the user's Agents stopped at goes on a card, the extension whose auth_relay contribution names it is asked
// to complete it with the account it is signed in with, once the link's source checks out (one of the user's own
// computers, a session known there, and a command of that session's last turn that printed the link as it is). Done,
// the Agent is told and no card goes up; otherwise the card says why Persona did not do it. It moved out of the root
// package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package authrelay

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the auth relay takes from the rest of the assistant: the platform's base (the user's language, the
// hub's hello, a computer as the hub lists it, a session, a device call and the log), and what it asks of the other
// parts in its own words (docs/server/architecture.md "The assistant root package"). The root's agents_work.go
// implements it.
type Host interface {
	platform.Base

	// AuthRelayer is the extensions in this process as the relay asks them; nil when there are none or they complete
	// no link.
	AuthRelayer() Relayer
	// Devs is the manager's own connections to the computers; nil when the assistant runs without a fleet.
	Devs() ports.Devices
	// SendToSession sends text to machine's session sid as the manager.
	SendToSession(ctx context.Context, machine string, sid string, text string) error
	// WorkEvent records an event of machine's session in the triage's log of work events (never the link).
	WorkEvent(machine string, session string, kind string, detail map[string]any)
	// SameTurn is the triage's rule for a session c that is still on the turn that ended at turnAt.
	SameTurn(c proto.Session, turnAt time.Time) bool
}

// Component is the auth relay. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the auth relay on h.
func New(h Host) *Component { return &Component{host: h} }
