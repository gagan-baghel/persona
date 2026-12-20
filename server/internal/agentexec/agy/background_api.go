package agy

import (
	"os"
	"time"

	agytranscript "github.com/nwverse/persona/server/internal/agentexec/agy/transcript"
	"github.com/nwverse/persona/server/internal/proto"
)

// BackgroundTasks is the reconciled background-task state. Its fields stay
// unexported so the library adds no exported-field record; callers use the
// accessors and the node root keeps a type alias for its white-box tests.
type BackgroundTasks = agyBackgroundTasks

// BackgroundAt reconciles steps at an explicit observation time.
func BackgroundAt(steps []agytranscript.AgyStep, conversation, dir string, brain *os.Root, now time.Time) BackgroundTasks {
	return agyBackgroundAt(steps, conversation, dir, brain, now)
}

// Background reconciles steps with no explicit observation time.
func Background(steps []agytranscript.AgyStep, conversation, dir string, brain *os.Root) BackgroundTasks {
	return agyBackground(steps, conversation, dir, brain)
}

// Running returns the running tasks.
func (b BackgroundTasks) Running() []proto.BackgroundTask { return b.running }

// Ended returns the ended tasks (newest-trimmed).
func (b BackgroundTasks) Ended() []proto.BackgroundTask { return b.ended }

// NextExpiry returns the soonest timer expiry, zero when none.
func (b BackgroundTasks) NextExpiry() time.Time { return b.nextExpiry }

// FiniteShellKind reports the finite-shell classifier kind for a task.
func (b BackgroundTasks) FiniteShellKind(id proto.BackgroundTaskID) (int, bool) {
	k, ok := b.finiteShells[id]
	return k, ok
}

// TaskOver reports whether the transcript ended the task or it was typed into
// at or after since.
func (b BackgroundTasks) TaskOver(id string, since time.Time) bool { return b.taskOver(id, since) }

// Apply projects the reconciled tasks onto a session row.
func (b BackgroundTasks) Apply(s *proto.Session) { b.apply(s) }

// WaitKind is the classifier value for a deliberately waiting shell.
const WaitKind = procWait

// BackgroundEndedLimit is the maximum number of ended tasks retained in the result.
const BackgroundEndedLimit = 20

// TaskEndIn reports the task-end regexp match for content, with the literal fast path.
func TaskEndIn(content string) []string { return agyTaskEndIn(content) }

// TaskMessageIn reports the [Message] regexp match for content.
func TaskMessageIn(content string) []string { return agyTaskMessageIn(content) }

// NewBackgroundTasks builds a reconciled result from already-projected running
// and ended tasks. The node root uses it when replaying companion rows into the
// same state shape.
func NewBackgroundTasks(running, ended []proto.BackgroundTask) BackgroundTasks {
	return agyBackgroundTasks{running: running, ended: ended}
}

// TaskPrefix is the notice prefix marking a background task start.
const TaskPrefix = agyTaskPrefix

// TaskEndRe is the task-end detection regexp (used by scale tests and input).
var TaskEndRe = agyTaskEnd

// TaskMessageRe is the [Message] extraction regexp.
var TaskMessageRe = agyTaskMessage

// TimerExpiryGrace allows the timer's own completion message to reach the export.
const TimerExpiryGrace = agyTimerExpiryGrace

// TaskLog validates and returns the local task log path, or "" when unsafe/absent.
func TaskLog(uri, dir, conversation, name string, brain *os.Root) string {
	return agyTaskLog(uri, dir, conversation, name, brain)
}

// FiniteShellCount reports how many running tasks were classified as finite shells.
func (b BackgroundTasks) FiniteShellCount() int { return len(b.finiteShells) }
