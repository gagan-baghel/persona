// Package sessionport is the extension-side, domain-neutral port for the authoritative meeting-session book
// (Wave B3, S2: meeting.session Core authority, Tracking #34719, PR-B3-6).
//
// It is the scalar, standard-library-only counterpart of the Core recording host's SessionPort: the recording
// extension needs the turn, Just-me, guest and room commands and reads, but it must not import any server/internal
// package, the public SDK wire types or protobuf. Every argument and result is therefore a plain Go basic type
// (context.Context, string, bool, time.Time, []string, error and func()). In particular the stopped session row is
// reduced to the two scalars the Core actually reads from it — its update time and its terminal status string — so no
// proto.Session leaks across the boundary.
//
// The Core side (server/internal/meetingsession/meetingsessionapp) provides a structural adapter over the one
// resident Service. Because this interface uses only basic types, that adapter satisfies Port without importing this
// package; the composition root (server/internal/modules/all) holds the compile-time interface assertion. This is an
// in-process structural contract, not a public RPC: it introduces no schema ID, scope or contribution, and the session
// hot path always runs in the manager process against the single resident service even when the recording extension
// also runs as a standalone stdio subprocess.
//
//persona:layer library
package sessionport

import (
	"context"
	"time"
)

// Port is the narrow meeting-session surface the recording extension needs. It has eleven commands and queries, each
// mapping one-to-one onto the Core SessionPort use cases. The Core owns the locks, persistence and all validity
// rules; the caller holds no lock and sees no internal type.
type Port interface {
	// SessionTurnSent marks a meeting batch about to start in machine's session and returns the mark time. A book
	// that cannot be read fails the send. domain is the linked recording id.
	SessionTurnSent(ctx context.Context, machine, session, domain string, persona bool) (time.Time, error)

	// SessionTurnUnsent takes back a mark sent at at when the send was refused and the turn never started.
	SessionTurnUnsent(machine, session string, at time.Time)

	// SessionTurnStopped applies a shown stopped session row to an open mark and reports whether it ended a turn.
	// stoppedAt is the row's update time and stoppedStatus is its node protocol status string; the Core maps the
	// terminal statuses to its own stop vocabulary. restarted reports whether the observation follows a restart.
	SessionTurnStopped(machine, session string, stoppedAt time.Time, stoppedStatus string, restarted bool) bool

	// SessionTurnRunning reports whether a meeting turn may be open now; a read error asks for conservative refusal.
	SessionTurnRunning(ctx context.Context, machine, session string) (bool, error)

	// SessionTurnAgentRunning reports whether an open non-Persona Agent turn runs on machine.
	SessionTurnAgentRunning(ctx context.Context, machine string) (bool, error)

	// SessionJustMeMark marks a provisional Just-me turn and returns the rollback the send path runs when it did not
	// deliver and the turn never started.
	SessionJustMeMark(machine, session string) func()

	// GuestOf reports machine's session is a guest and returns its granted tools; an unreadable book errors.
	GuestOf(ctx context.Context, machine, session string) ([]string, bool, error)

	// RoomOf returns the recording whose room machine's session is; false when it is no room, an error when unreadable.
	RoomOf(ctx context.Context, machine, session string) (string, bool, error)

	// GuestSetRoom registers machine's session as a room for domain with the given tools; no tools means the host's
	// default room tool list.
	GuestSetRoom(ctx context.Context, machine, id, domain string, tools ...string) error

	// GuestDrop forgets a guest or room conversation and its runtime mirrors.
	GuestDrop(ctx context.Context, id string) error

	// IsRoom reports whether session is a meeting room on any machine; what cannot be told is no room.
	IsRoom(session string) bool
}
