package runtimeextras

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// AgyMainPolicy resolves the supervision instructions delivered to an Antigravity main conversation.
// Antigravity inlines supervision instructions into its session AGENTS.md rule file and enforces hardcoded protection
// boundaries on supervision paths, so it must never be instructed to read .persona-supervision.md from disk:
//   - When policy is already full inline instructions (e.g. guided mode), keep it inline instead of shortening to a pointer.
//   - When policy is a file-backed pointer (e.g. direct/autonomous mode), inline the prepared full reference when
//     available, or fall back to the inline-only pointer that omits the file-read instruction.
func AgyMainPolicy(prepared string, role assistantwire.SupervisionRole, policy string) string {
	if role != assistantwire.SupervisionRoleMain || policy == "" {
		return policy
	}
	if autonomous, ok := prompts.MatchSupervisionPointer(policy); ok {
		if prepared != "" && !strings.Contains(prepared, prompts.SupervisionReferenceFile) {
			return prepared
		}
		return prompts.RenderSupervisionPointerInline(prompts.SupervisionParts{Autonomous: autonomous})
	}
	if policy == prompts.RenderGuidedSupervisionPointer() {
		if prepared != "" && !strings.Contains(prepared, prompts.SupervisionReferenceFile) {
			return prepared
		}
		return prompts.RenderSupervisionPointerInline(prompts.SupervisionParts{})
	}
	return policy
}

// RuntimeMainPolicy applies AgyMainPolicy when delivering supervision instructions to an Antigravity main conversation.
func RuntimeMainPolicy(isAgyMain bool, prepared string, role assistantwire.SupervisionRole, policy string) string {
	if !isAgyMain {
		return policy
	}
	return AgyMainPolicy(prepared, role, policy)
}
