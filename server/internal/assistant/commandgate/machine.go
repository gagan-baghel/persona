package commandgate

import (
	"path/filepath"

	"github.com/nwverse/persona/server/internal/proto"
)

// ForOtherMachine is what another personal machine's gate gets for the assistant conversations the manager starts
// there (a Lark /agent placed on it, #5479): the rules and lark-cli's name, so its lark-cli calls go by lark-cli's own
// risk levels instead of all being confirmed. It also gets relayed command gates without their Env or Auth: the local
// node generates their wrappers and proxy, and the manager retrieves the credentials when it answers gate.relay. Direct
// command gates, the extensions' MCP servers and the manager computer's profile stay here; that machine uses its
// lark-cli's default profile, and an absolute bin is looked up there by its base name.
func ForOtherMachine(cfg proto.AssistantLark) proto.AssistantLark {
	out := proto.AssistantLark{Rules: cfg.Rules, Policy: cfg.Policy, OutboundVoiceGate: cfg.OutboundVoiceGate,
		WriteBoundary:                 cfg.WriteBoundary,
		ApprovalInlinePreview:         cfg.ApprovalInlinePreview,
		ApprovalInlinePreviewMaxChars: cfg.ApprovalInlinePreviewMaxChars,
		AutoMemoryOff:                 cfg.AutoMemoryOff}
	for _, g := range cfg.Gates {
		if !g.Relay || g.BaseEnv == "" || g.SocketEnv == "" {
			continue
		}
		g.Env, g.Auth = nil, nil
		out.Gates = append(out.Gates, g)
	}
	if cfg.CLI != nil {
		out.CLI = &proto.LarkCLI{Bin: cfg.CLI.Bin}
		if out.CLI.Bin != "" {
			out.CLI.Bin = filepath.Base(out.CLI.Bin)
		}
	}
	return out
}
