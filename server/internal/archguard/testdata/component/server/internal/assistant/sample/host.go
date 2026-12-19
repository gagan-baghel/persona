package sample

import "github.com/nwverse/persona/server/internal/assistant/platform"

// Host is what the sample component takes from the rest of the assistant: the platform's base (the store, the user's
// language and time zone, the calls to the machines and to the hub's apps, the sessions and devices, the events, the
// pushes, the run's context and the log), and nothing else yet.
//
// What belongs here is what this component alone asks of another part of the assistant, one value or one answer at a
// time, each method named in the component's own words and answered by the root's sample_wire.go. A collaborator does
// not: a Host that hands over another component, or a helper that hands out more methods, is the root package with
// another import path. What many components ask for does not either: that is a narrow port of
// internal/assistant/platform, declared beside platform.Base, so the root answers it once for all of them.
//
// The width guard holds this (#24451): it counts the methods a Host declares over platform.Base, caps a new component's
// at 30, and lets the count only fall. A method that is no longer asked for goes, here and in the root's adapter.
type Host interface {
	platform.Base
}
