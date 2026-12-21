package prompts

// The direct prompt profile (docs/assistant/assistant.md "Prompt profiles"): under assistant.orchestration_policy =
// autonomous, unless assistant.prompt_direct is stored false, Persona is only the medium between the main
// conversation's model and the owner's devices and data. The main conversation gets a minimal instruction file
// (assistant/direct_claude_md), a short supervision pointer in place of its role policy (assistant/supervision_pointer,
// the complete policy written beside it as SupervisionReferenceFile), and a per-turn context that keeps only the time,
// the conversation marker and what needs the owner now (assistant/context_direct, assistant/snapshot_direct). The
// standard profile renders none of these.

// SupervisionReferenceFile is the file in the main conversation's directory that holds its complete supervision
// policy under the direct profile; the node writes it from assistant.prepare's supervision_reference.
const SupervisionReferenceFile = ".persona-supervision.md"

type supervisionPointer struct {
	File       string
	Autonomous bool
}

// RenderSupervisionPointer is what the direct profile's main conversation gets in its system prompt instead of the
// supervision policy p would render: where the complete policy is and the two calls every supervision turn ends with.
func RenderSupervisionPointer(p SupervisionParts) string {
	return render("assistant/supervision_pointer", supervisionPointer{File: SupervisionReferenceFile, Autonomous: p.Autonomous})
}

// RenderSupervisionPointerInline renders the direct supervision pointer without instructing the model to read
// SupervisionReferenceFile from disk. Runtimes such as Antigravity enforce hardcoded protection boundaries on
// supervision paths and inline supervision rules via AGENTS.md instead.
func RenderSupervisionPointerInline(p SupervisionParts) string {
	return render("assistant/supervision_pointer", supervisionPointer{Autonomous: p.Autonomous})
}

// MatchSupervisionPointer reports whether policy is a file-backed direct supervision pointer rendered by
// RenderSupervisionPointer, returning whether it is the autonomous variant.
func MatchSupervisionPointer(policy string) (autonomous bool, ok bool) {
	if policy == RenderSupervisionPointer(SupervisionParts{Autonomous: true}) {
		return true, true
	}
	if policy == RenderSupervisionPointer(SupervisionParts{}) {
		return false, true
	}
	return false, false
}

type snapshotDirect struct {
	Snapshot
	Language string
}

// FailedStarts are the open to-dos whose Agent did not start and still wait on the owner: the standard snapshot marks
// them in its to-do index, which the direct one leaves to the tools.
func (d snapshotDirect) FailedStarts() []SnapshotOpenTodo {
	var out []SnapshotOpenTodo
	for _, t := range d.OpenTodos {
		if t.Failed {
			out = append(out, t)
		}
	}
	return out
}

// Held are the recent notifications quiet mode kept from ringing: the owner may not have seen them. The rest of the
// recently notified list (there so the standard profile does not say the same thing twice) is left to the tools.
func (d snapshotDirect) Held() []SnapshotNotified {
	var out []SnapshotNotified
	for _, n := range d.Notified {
		if n.Held {
			out = append(out, n)
		}
	}
	return out
}

// RenderSnapshotDirect is the direct profile's per-turn snapshot of s: the time, sources that need signing in again,
// the Agents, questions, approvals and plans waiting on the owner, and the exceptions the standard snapshot asks to
// report (failed starts, scheduled runs that did not succeed, notifications quiet mode held back), each only when
// there is one. Everything else is left to the tools. language is the owner's by its own name ("" is Chinese).
func RenderSnapshotDirect(s Snapshot, language string) string {
	return render("assistant/snapshot_direct", snapshotDirect{Snapshot: s, Language: language})
}
