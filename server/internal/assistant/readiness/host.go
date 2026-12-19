// Package readiness is the main conversation's readiness (docs/assistant/onboarding.md 4.4, 5.1): whether it can
// answer now and, when not, the first thing missing, for the clients' setup card and checklist; the one-word probe of
// the conversation's next turn behind "Try it"; and the record the readiness keeps in the settings (the probe, a
// completed turn, a refused start, the user's "Later"). It moved out of the root package as one component (#7891): it
// reaches the rest of the assistant only through its Host, and the root reaches it only through its exported methods.
// The main conversation as its machine lists it stays in the root (readiness_wire.go), with the fleet it reads.
//
//persona:layer application
package readiness

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the readiness takes from the rest of the assistant: the platform's base and routes, and what it reads
// of the settings, the fleet and the models, each in its own words (docs/server/architecture.md "The assistant root
// package"). The root's readiness_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// HistoryTimeout bounds a store write the readiness makes detached from its client (the root's historyTimeout,
	// which tests shorten).
	HistoryTimeout() time.Duration
	// LatestTurnError is sess's turn error and its kind, whatever its state now (fleet.go).
	LatestTurnError(sess proto.Session) (text, kind string)
	// MainChat is the main conversation's machine and id as the settings hold them, and whether a main conversation
	// was replaced (it answered long ago).
	MainChat(ctx context.Context) (machine, conversation string, replaced bool)
	// MainLauncherNow is Model configuration › Main chat's launcher.
	MainLauncherNow(ctx context.Context) string
	// MainSession is the main conversation as its machine lists it, decorated: its turn error read off its last words
	// and coded, an upstream outage marked; false when the machine lists none.
	MainSession(ctx context.Context, machine, conversation string) (proto.Session, bool)
	// Models is the models component: the launchers, their health and the model configuration.
	Models() *models.Component
	// NodeAnnounced says machine's node announced capability; false when the manager cannot ask.
	NodeAnnounced(machine, capability string) bool
	// PendingAssistantMachine is the computer waiting to be confirmed for the main conversation (machine_trust.go).
	PendingAssistantMachine(ctx context.Context) (assistantwire.Device, bool)
	// SendModel shapes p as the send path runs conversation sid's next turn on machine: its kept pick, else Model
	// configuration › Main chat (start.go).
	SendModel(ctx context.Context, machine, sid string, p map[string]any, lang i18n.Lang) error
	// SessionTurnErrorCode is the code of sess's turn error (fleet.go).
	SessionTurnErrorCode(sess proto.Session) string
	// TurnErrorCode is the code of a turn error's text (fleet.go).
	TurnErrorCode(text string) string
}

// Component is the readiness on a Host, with the state the Service held before the move: the record read from the
// settings, the probe on its way, and the machines' Claude Code versions and sign-in status. A Service gets it at its
// first use (the root's readiness_wire.go).
type Component struct {
	host  Host
	ready readinessBook
}

// New is the readiness on h.
func New(h Host) *Component { return &Component{host: h} }
