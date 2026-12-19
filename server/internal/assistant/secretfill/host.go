// Package secretfill is filling secrets into a page in the browser or into an app (docs/extensions/secret-providers.md
// "Filling a page in the browser", #20352): the extensions' browser_run and computer_run read the references, check
// each item against the page or the app and ask here whether the computer can take a fill and who approves it
// (extmgr's Options.SecretFillReady and ApproveSecretFill, which the manager wires to the root's secret_fill.go). It
// also says why a computer's node cannot take a secret, for a fill and for an Agent's hand-off, and what machines_list
// shows of it. It moved out of the root package as one component (docs/server/architecture.md "The assistant root
// package"): it reaches the rest of the assistant only through its Host, and the root reaches it only through its
// exported names.
//
//persona:layer application
package secretfill

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what a fill takes from the rest of the assistant: the platform's base (the hub's hello, a computer as the
// hub lists it, the user's language and the log), and what it asks of the other parts in its own words
// (docs/server/architecture.md "The assistant root package"). The root's secret_fill.go implements it.
type Host interface {
	platform.Base

	// PhysicalNodes is the devices' word on what each computer's node announced, asked of the physical devices (the
	// logical ones do not pass it on); nil when they cannot say.
	PhysicalNodes() Nodes
	// KnowsMachine is whether this manager connects machine.
	KnowsMachine(machine string) bool
	// FillSecrets is what a fill asks of the provider extensions; nil when this manager has none.
	FillSecrets() Secrets
	// HandoffUserTurn is whether the last turn of conversation self on machine is one the user sent themselves.
	HandoffUserTurn(ctx context.Context, machine, self string) bool
	// AskSecretForm puts ix on the manager's own secret or form card and waits for its answer.
	AskSecretForm(ctx context.Context, ix proto.Interaction) (proto.Resolution, error)
	// TakeHandoffClaim takes the approval that claimed hand-off card id, and forgets it: the device the hub vouched
	// for and whether the approval said Always; ok is false when no approval from such a device claimed it.
	TakeHandoffClaim(id string) (deviceID string, always, ok bool)
	// TakeHandoffPush takes the hub's answer to hand-off card id's push, and forgets it. expired is what the card's
	// tool says when the card expired unanswered after waited: whether any device could have alerted the user.
	TakeHandoffPush(id string) (expired func(waited time.Duration) string)
	// OwnerCardMaxWait is how long a card only the owner can answer waits while nobody has seen it.
	OwnerCardMaxWait() time.Duration
	// HandoffCardWait is how long a hand-off card waits for its answer once seen.
	HandoffCardWait() time.Duration
}

// Nodes is the devices' word on what a computer's node announced (the root's nodeAnnouncer).
type Nodes interface {
	NodeAnnounced(id, capability string) bool
}

// Secrets is what a fill asks of the provider extensions (extmgr.Manager): the provider of an item, whether Always
// rules cover filling it into a site on a computer, and keeping new ones.
type Secrets interface {
	SecretProviderOf(reference string) (extension.SecretProvider, bool)
	FillRuleCovers(ctx context.Context, item, site, machine string) bool
	AddHandoffRules(ctx context.Context, rules []extmgr.HandoffRule) error
}

var _ Secrets = (*extmgr.Manager)(nil)

// Component is the fill. It holds no state of its own, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the fill on h.
func New(h Host) *Component { return &Component{host: h} }
