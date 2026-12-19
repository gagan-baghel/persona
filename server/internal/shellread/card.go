package shellread

import "github.com/nwverse/persona/server/internal/proto"

// shellTools are the tools that run their input as a shell command: Claude Code's and Codex's Bash, and Codex's
// exec_command and shell.
var shellTools = map[string]bool{"Bash": true, "exec_command": true, "shell": true}

// PermissionCard reports whether permission card ix asks only to run a shell command that ToolInput proves read-only.
// A card a command gate examined, an outward write, a form or a secret, an editable or sender-picking send and an
// owner proposal keep their own path.
func PermissionCard(ix proto.Interaction) bool {
	if ix.Kind != proto.IxPermission || !shellTools[ix.ToolName] || ix.GatedCommand != nil || ix.OutwardWrite ||
		ix.Secret || len(ix.Fields) > 0 || ix.Elicitation != nil || ix.EditableText != "" || len(ix.SenderOptions) > 0 ||
		ix.OwnerProposal || ix.ApprovalBatchID != "" {
		return false
	}
	return ToolInput(ix.ToolInput)
}
