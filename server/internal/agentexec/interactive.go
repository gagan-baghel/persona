package agentexec

// Interactive terminal-start rules shared by the node's start path. These are
// pure family facts: machine discovery, the live runtime connection and the
// bridge that owns a driver stay in the node and move to AdapterKey indexing
// with W5-7.

// CursorProgram is the Cursor CLI executable an interactive terminal start
// types when the launcher is the agent itself.
const CursorProgram = "cursor-agent"

// WorkAgent is how one of the work-agent families is driven in a herdr pane.
// Herdr is the canonical family herdr reports for the pane agent; Program is
// the executable Persona types for the agent's own launcher. They differ for
// Cursor, whose family is "cursor" but whose program is "cursor-agent".
type WorkAgent struct {
	Herdr   Family
	Program string
}

// WorkAgentForFamily returns the terminal work-agent descriptor for the
// families that start as a typed CLI in a herdr pane: pi, Cursor and
// Antigravity. Claude Code, Codex, TraeX and OMP have their own start paths,
// and an unknown family is not a work agent.
func WorkAgentForFamily(family Family) (WorkAgent, bool) {
	switch family {
	case FamilyPi:
		return WorkAgent{Herdr: FamilyPi, Program: string(FamilyPi)}, true
	case FamilyCursor:
		return WorkAgent{Herdr: FamilyCursor, Program: CursorProgram}, true
	case FamilyAgy:
		return WorkAgent{Herdr: FamilyAgy, Program: string(FamilyAgy)}, true
	default:
		return WorkAgent{}, false
	}
}

// SupportsEngineSwitch reports whether a family takes part in cross-engine
// terminal switching (Claude Code, Codex and Antigravity). Other families can
// start in a pane but are not switch targets.
func SupportsEngineSwitch(family Family) bool {
	switch family {
	case FamilyClaude, FamilyCodex, FamilyAgy:
		return true
	default:
		return false
	}
}
