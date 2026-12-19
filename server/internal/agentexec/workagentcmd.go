package agentexec

import (
	"github.com/nwverse/persona/server/internal/proto"
)

// Interactive work-agent command rules. These are pure string construction for
// the typed CLI a terminal pane runs; the node supplies shell-aware quoting and
// the resolved runtime. The first message is delivered separately once the agent
// is up, so the command here carries model/effort/mode flags only.

// AgyModeFlags returns Antigravity's own flags for a Persona permission mode
// (agy --help: --dangerously-skip-permissions, --mode accept-edits|auto|plan).
// The empty string is the CLI's own approval and also covers a legacy record
// that kept no mode.
func AgyModeFlags(mode string) string {
	switch mode {
	case proto.ModeBypass:
		return " --dangerously-skip-permissions"
	case "acceptEdits":
		return " --mode accept-edits"
	case "auto":
		return " --mode auto"
	case proto.ModePlan:
		return " --mode plan"
	}
	return ""
}

// CursorModeFlags returns cursor-agent's own flags for a permission mode
// (cursor-agent --help): Allow all is --force, read-only is --mode plan. Any
// other mode keeps Cursor's own approvals and allowlist. Every Cursor start also
// gets --trust from WorkAgentCommand.
func CursorModeFlags(mode string) string {
	switch mode {
	case proto.ModeBypass:
		return " --force"
	case proto.ModePlan:
		return " --mode plan"
	}
	return ""
}

// WorkAgentCommand builds the command line a start types into a pane for one of
// the WorkAgent families. launcher is the launcher's own command (which may be a
// wrapper or a remote row); program is the canonical executable from
// WorkAgentForFamily. When the launcher is empty, the program itself, or a
// canonical work-agent family name, the canonical program is used instead.
// quote renders a value for the node's login shell (POSIX or PowerShell).
func WorkAgentCommand(launcher, program, model, effort, mode, settingsJSON string, quote func(string) string) string {
	cmd := launcher
	if launcher == "" || launcher == program || isWorkAgentFamilyName(launcher) {
		cmd = program
	}
	if model != "" {
		cmd += " --model " + quote(model)
	}
	if program == string(FamilyAgy) && effort != "" && !proto.IsOrchestratorModelID(model) {
		cmd += " --effort " + quote(effort)
	}
	if program == string(FamilyAgy) && settingsJSON != "" {
		cmd += " --settings " + quote(settingsJSON)
	}
	if program == string(FamilyAgy) {
		cmd += AgyModeFlags(mode)
	}
	if program == CursorProgram {
		cmd += " --trust" + CursorModeFlags(mode)
	}
	if program == string(FamilyPi) {
		cmd += " --approve"
	}
	return cmd
}

// isWorkAgentFamilyName reports whether name is a canonical work-agent family
// identifier (pi, cursor, agy), matching the node's historical name rule.
func isWorkAgentFamilyName(name string) bool {
	_, ok := WorkAgentForFamily(Family(name))
	return ok
}
