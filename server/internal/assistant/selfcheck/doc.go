// Package selfcheck implements pure, read-only, fail-open aggregation and
// rendering for the assistant daily self-check report, including:
//   - 24h and 7d output and token efficiency (completed todos, PR/MR
//     deliverables, independent auto-review clean/blocking/failed rates, and
//     tokens per completed todo),
//   - size-only instruction and notes bloat auditing (assistant.notes, active
//     direction notes, and bound repository AGENTS.md / CLAUDE.md files) that
//     never returns or logs file contents, and
//   - deterministic recommendations, summary line rendering, and concurrency
//     sweep-line helpers shared with the assistant root package.
//
//persona:layer library
package selfcheck

import "time"

const (
	// TopLimit bounds hotspot lists in a self-check report.
	TopLimit = 5
	// RecMaxPerBucket caps repeated recommendations per category bucket.
	RecMaxPerBucket = 3

	// AssistantNotesWarnBytes is the warning size threshold for assistant.notes (12 KiB).
	AssistantNotesWarnBytes int64 = 12 * 1024
	// AssistantNotesCriticalBytes is the critical size threshold for assistant.notes (24 KiB).
	AssistantNotesCriticalBytes int64 = 24 * 1024

	// DirectionNotesWarnBytes is the warning size threshold for active direction notes (8 KiB).
	DirectionNotesWarnBytes int64 = 8 * 1024
	// DirectionNotesCriticalBytes is the critical size threshold for active direction notes (16 KiB).
	DirectionNotesCriticalBytes int64 = 16 * 1024

	// RepoInstructionWarnBytes is the warning size threshold for bound repository AGENTS.md / CLAUDE.md (24 KiB).
	RepoInstructionWarnBytes int64 = 24 * 1024
	// RepoInstructionCriticalBytes is the critical size threshold for bound repository AGENTS.md / CLAUDE.md (32 KiB).
	RepoInstructionCriticalBytes int64 = 32 * 1024

	// ExtensionInstructionsWarnBytes is the warning size threshold for persistent extension instructions (12 KiB).
	ExtensionInstructionsWarnBytes int64 = 12 * 1024
	// ExtensionInstructionsCriticalBytes is the critical size threshold for persistent extension instructions (19 KiB).
	ExtensionInstructionsCriticalBytes int64 = 19 * 1024

	// BloatMaxRepos caps deduplicated bound repositories probed per self-check call.
	BloatMaxRepos = 20
	// BloatRepoProbeTimeout caps the combined wall-clock budget for all repository instruction probes.
	BloatRepoProbeTimeout = 2 * time.Second
	// BloatMaxReadBytes caps bytes read into memory when counting lines for a repository instruction file.
	BloatMaxReadBytes int64 = 512 * 1024
	// BloatTopRecLimit caps how many bloated surfaces are listed in the bloat recommendation message.
	BloatTopRecLimit = 3
)

// InstructionFileNames are the repository-root instruction files checked by the bloat audit.
var InstructionFileNames = []string{"AGENTS.md", "CLAUDE.md"}
