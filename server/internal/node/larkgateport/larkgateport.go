// Package larkgateport connects the lark module's node-side gate rules to internal/node without core importing
// internal/modules/lark (#13404). When the lark module is excluded (persona_without_lark, persona_core_only) or
// switched off (moduleswitch.FromFeatures), Get returns nil; generic proto.CommandGate handling stays in core.
//
//persona:layer library
package larkgateport

import "github.com/nwverse/persona/server/internal/moduleswitch"

const (
	BoundaryOrdinary = 0
	BoundaryOutbound = 1
	BoundaryDeletion = 2
)

// Gate supplies Feishu/Lark-specific node gate rules, bypass exemptions, and card wording.
type Gate interface {
	CLIRead(method, risk string) bool
	ClassifyAction(method, path string) (what string, boundary int, matched bool)
	CLIBypassSafe(path, risk string, args []string) bool
	CLIBotActor(args []string) bool
	ActorLabel(args []string) string
	CLISummary(method, path, risk string, args []string, what string) string
	DefaultTitle() string
	// CommandFamily returns the stable binary-plus-domain key for a parsed call (e.g. "lark-cli:base").
	CommandFamily(method, path string) string
	// IsMessageSend reports a broad IM send/reply/forward route, including renamed or unknown send-like
	// shortcuts that the exact action table does not name. It is the fail-closed net for the hard boundary.
	IsMessageSend(method, path string) bool
	// IsOutboundEmit is the complete hard-boundary net for a parsed CLI route: IM messages plus comment/reply,
	// reaction, mail and share-to-chat emits across every domain, with reads and deletes excluded. The node red
	// line uses it so a real lark-cli verb the taxonomy does not name still cannot gain a family/Always grant.
	IsOutboundEmit(method, path string) bool
	// CLIBotOutbound reports the one documented actor exemption: an exact im +messages-send/+messages-reply
	// shortcut whose last --as value is bot. Raw API calls, mail and comments can never claim it.
	CLIBotOutbound(path string, args []string) bool
}

var port = moduleswitch.NewPort[Gate]("node/larkgateport")

// Provide registers the lark module's node gate under its module id; internal/modules/all/node calls it from init.
func Provide(module string, g Gate) { port.Provide(module, g) }

// Get returns the lark module's node gate, or nil when excluded by build tags or switched off in s.
func Get(s moduleswitch.Set) Gate {
	g, _ := port.Get(s)
	return g
}
