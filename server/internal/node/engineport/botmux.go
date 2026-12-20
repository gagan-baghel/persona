package engineport

import (
	"context"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// BotmuxHost is the strongly typed, optional surface of the Feishu BotMux terminal host. It extends the shared
// host.Host contract with the BotMux-specific owner, capability and structured-turn operations the node root's
// bridge drives. The concrete implementation lives in the optional engines-extra module; the composition root adapts
// it to this interface. A build without engines-extra (or one the hub switched off) supplies no Botmux value at all,
// so the node registers no BotMux host and answers owner candidates with an empty list.
type BotmuxHost interface {
	host.Host

	// SetOwner records the BotMux Owner Union ID the hub handed down; "" clears it.
	SetOwner(owner proto.BotmuxOwnerUnionID)
	// ExternalTriggerNotice says why this instance sends as the plain external-event trigger, "" when it sends as owner.
	ExternalTriggerNotice() proto.BotmuxExternalTriggerReason
	// RefreshCapsAsync probes the instance capabilities off the caller's goroutine when needed.
	RefreshCapsAsync(sessionID string)
	// CachedSessionTurns returns only the already-cached structured turns (no IO).
	CachedSessionTurns(sessionID string) []transcript.BotmuxTurn
	// SessionTurns returns the cached plus incrementally fetched structured turns. The bool reports a capability change.
	SessionTurns(ctx context.Context, sessionID string) ([]transcript.BotmuxTurn, bool)
	// RefreshSessionTurnsAsync deduplicates a bounded background fetch and calls onChange with the previous turns.
	RefreshSessionTurnsAsync(ctx context.Context, sessionID string, onChange func(previous []transcript.BotmuxTurn))
}

// Botmux owner-refusal wire codes (botmux's 403 errorCode). The node maps them to its localized refusal reasons.
const (
	BotmuxCodeOwnerUnresolved = "owner_unresolved"
	BotmuxCodeOwnerMismatch   = "owner_mismatch"
)

// Botmux is the module-provided BotMux factory and read-only classifiers. The engines-extra composition adapter
// implements it with the moved host package; the node bridge depends only on this interface, never on the module.
// There is no map[string]any degradation.
type Botmux interface {
	// OpenHost builds a fresh BotMux host for the resolved CLI binary.
	OpenHost(bin string, logf func(string, ...any)) BotmuxHost
	// FindBin resolves the installed BotMux CLI ("" when absent).
	FindBin() string
	// OwnerCandidates scans the machine's bots.json for owner union ids.
	OwnerCandidates() proto.BotmuxOwnerCandidates
	// OwnerRefusalKind classifies a BotMux 403 owner refusal into its botmux error code; ok is false for other errors.
	OwnerRefusalKind(err error) (kind string, ok bool)
	// DaemonDown classifies a "the bot's daemon did not answer" delivery refusal into app and reason; ok is false otherwise.
	DaemonDown(err error) (app, why string, ok bool)
}

var botmuxPort = moduleswitch.NewPort[Botmux]("node/engineport/botmux")

// ProvideBotmux registers the engines-extra BotMux implementation under its module id. The composition root calls it
// from init; a trimmed build compiles that root file out and the port stays empty.
func ProvideBotmux(module string, b Botmux) { botmuxPort.Provide(module, b) }

// GetBotmux returns the active BotMux implementation, or false when this build omits engines-extra or the hub switched
// the module off.
func GetBotmux(set moduleswitch.Set) (Botmux, bool) { return botmuxPort.Get(set) }
