package agentexec

// RPC purpose tokens for the launchers.check / launchers.models wire methods.
// They are the rolling-upgrade vocabulary clients and the hub send; the semantic
// enum is LaunchPurpose, so the node keeps no parallel purpose enumeration.
const (
	PurposeWireAssistant = "assistant"
	PurposeWireModelRun  = "model_run"
)

// ParsePurposeWire adapts one RPC purpose token to the unified LaunchPurpose.
// An unrecognized token reports unset, matching the historical context
// behavior where the caller's default route applies.
func ParsePurposeWire(purpose string) (LaunchPurpose, bool) {
	switch purpose {
	case PurposeWireAssistant:
		// Discovery and checks follow the process that runs the conversation,
		// independently of the computer's engine for ordinary Agents.
		return HostedAssistant, true
	case PurposeWireModelRun:
		// The isolated model.run path (Antigravity background model-group
		// tests) so wrapper or isolation failures under HOME=isoHome surface.
		return ModelInvocation, true
	default:
		return 0, false
	}
}

// CheckArgv is the one-turn, non-interactive invocation a health check gives a
// headless CLI: Before is the prefix before the persistence flag, NoSave is
// that flag ("" for none), and After is the suffix following it.
type CheckArgv struct {
	Before string
	NoSave string
	After  string
}

// CheckArgs is the read-only health-check argv rule for a canonical family.
// The arguments go only to the families whose CLIs accept them: Codex's
// `exec … --skip-git-repo-check` was rejected by pi (#8194), so pi uses its own
// print mode. Antigravity, Oh My Pi and an unknown family get -p alone. quote
// renders the prompt for the node's login shell (POSIX or PowerShell).
func CheckArgs(family Family, prompt string, quote func(string) string) CheckArgv {
	q := quote(prompt)
	switch family {
	case FamilyClaude:
		return CheckArgv{
			Before: ` -p ` + q + ` --output-format json --max-turns 1`,
			NoSave: "--no-session-persistence",
		}
	case FamilyCodex, FamilyTraex: // one non-interactive turn
		return CheckArgv{
			Before: ` exec`,
			NoSave: "--ephemeral",
			After:  ` --skip-git-repo-check ` + q,
		}
	case FamilyPi:
		return CheckArgv{Before: ` -p ` + q, NoSave: "--no-session"}
	case FamilyCursor:
		return CheckArgv{Before: ` -p ` + q + ` --trust`}
	default:
		return CheckArgv{Before: ` -p ` + q}
	}
}
