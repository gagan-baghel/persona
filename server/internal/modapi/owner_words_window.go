package modapi

import (
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The one-off triage of a past window (docs/assistant/owner-utterances.md "Sorting a past window"): the backfill fills
// the queue for a window the triage's rounds never reach (they take the last 48 hours), and a window run sorts it,
// inside the running manager, under the rounds' own lease, with a limit on the tasks it opens.

// OwnerUtteranceWindow asks for a window run: the pending lines the owner has not corrected that arrived in
// [Since, Until), sorted oldest first, opening at most MaxNew tasks (1 to OwnerUtteranceWindowMostNew). DryRun asks
// for a measurement instead (#28779): every line of the window, whatever its state, sorted with the triage's own
// model, and nothing written (no verdict, link, task or lease).
type OwnerUtteranceWindow struct {
	Since, Until time.Time
	MaxNew       int
	DryRun       bool
}

// OwnerUtteranceWindowDefaultNew is the most tasks a window run opens when the caller names no limit;
// OwnerUtteranceWindowMostNew the highest limit it takes.
const (
	OwnerUtteranceWindowDefaultNew = 30
	OwnerUtteranceWindowMostNew    = 500
)

// OwnerUtteranceWindowState is where a window run stands: running, or how it ended.
type OwnerUtteranceWindowState string

const (
	// OwnerUtteranceWindowRunning: it still sorts.
	OwnerUtteranceWindowRunning OwnerUtteranceWindowState = "running"
	// OwnerUtteranceWindowDone: it offered every pending line of the window to the model.
	OwnerUtteranceWindowDone OwnerUtteranceWindowState = "done"
	// OwnerUtteranceWindowMaxNew: it stopped before opening one task more than its limit; the line that would have
	// opened it and every line after it stay pending.
	OwnerUtteranceWindowMaxNew OwnerUtteranceWindowState = "max_new"
	// OwnerUtteranceWindowFailed: a model call or the database failed; the lines it had not written stay pending.
	OwnerUtteranceWindowFailed OwnerUtteranceWindowState = "failed"
	// OwnerUtteranceWindowLeaseLost: another holder took the triage's lease over; the rest stay pending for it.
	OwnerUtteranceWindowLeaseLost OwnerUtteranceWindowState = "lease_lost"
	// OwnerUtteranceWindowStopped: the manager stopped, or the module was switched off, while it ran.
	OwnerUtteranceWindowStopped OwnerUtteranceWindowState = "stopped"
)

// OwnerUtteranceWindowRun is a window run: what it was asked, where it stands (Detail says why a failed run stopped,
// never with the owner's words), when it started and ended (Finished is zero while it runs), how many batches it
// sorted, what it did (Report; Left is the window's pending lines the owner has not corrected, counted when it
// ended), the tasks it opened, its model calls and their tokens, and per line it wrote what the line became (Rows,
// oldest first; only where the caller asked for them).
type OwnerUtteranceWindowRun struct {
	Window                                     OwnerUtteranceWindow
	State                                      OwnerUtteranceWindowState
	Detail                                     string
	Started, Finished                          time.Time
	Batches                                    int
	Report                                     OwnerUtteranceTriageReport
	Opened                                     []OwnerUtteranceWindowTask
	Calls                                      int
	InputTokens, CacheReadTokens, OutputTokens int
	Rows                                       []OwnerUtteranceWindowRow
}

// OwnerUtteranceWindowTask is a task a window run opened, with its title.
type OwnerUtteranceWindowTask struct {
	Task  assistantwire.TaskID
	Title string
}

// OwnerUtteranceWindowRow is what a window run made of one line, for a hand check: the line, when and where it
// arrived and the rule that kept it, its words (masked as stored, on one line, cut to 300 characters), the verdict
// (task, new_task, not_task or unsure) with its task, the task's title and project, and the reason; for a line that
// is the owner's standing instruction for a direction, the direction's name and why (#29466; "" for none).
type OwnerUtteranceWindowRow struct {
	Line                     OwnerUtteranceID
	At                       time.Time
	Channel                  OwnerUtteranceChannel
	Rule                     OwnerUtteranceRule
	Text                     string
	Verdict                  OwnerUtteranceVerdict
	Task                     assistantwire.TaskID
	Title, Project, Reason   string
	Standing, StandingReason string
}

// What a window run answers when it cannot start.
var (
	// ErrOwnerUtteranceTriageBusy: a round of the triage, or another manager's window run, holds the triage's lease now.
	ErrOwnerUtteranceTriageBusy = errors.New("a triage of the owner's words holds its lease now; try again in a minute")
	// ErrOwnerUtteranceWindowRunning: this manager's window run is still going.
	ErrOwnerUtteranceWindowRunning = errors.New("a window triage of the owner's words is still running")
)
