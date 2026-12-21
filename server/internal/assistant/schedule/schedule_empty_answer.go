package schedule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulebackoff"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// failEmpty extends t's persisted empty-answer streak by one (#26235) against its current fingerprint input
// (Component.emptyInputOf) and reports whether it reached the cap.
func (t *Task) failEmpty(now time.Time, input string) bool {
	return schedulebackoff.FailEmpty(&t.EmptyAnswerFails, &t.EmptyAnswerUntil, &t.EmptyAnswerInput, input, now)
}

// resetEmpty clears t's empty-answer streak after a real success, owner recovery, or an expired pause cooldown.
func (t *Task) resetEmpty() {
	schedulebackoff.ResetEmpty(&t.EmptyAnswerFails, &t.EmptyAnswerUntil, &t.EmptyAnswerInput)
}

// emptyInput fingerprints what a run of t sends and where (its prompt, model, effort, permissions, machine and
// conversation): an empty-answer streak recorded against another fingerprint no longer holds the task back, so an
// owner's meaningful edit, whichever route made it, lets it run again. Titles, times and run bookkeeping are left out.
// own is the task's own launcher / model / effort from its model record (task.<id>): the apps' edits and the schedule
// tools write them there, not into the Task, whose fields carry them only for tasks stored before the record. A
// task without its own binding keeps the fingerprint it had before the record was folded in. The main chat's or a
// global model change is not the task's own and does not release it.
func (t Task) emptyInput(own assistantwire.ModelBinding) string {
	fields := []any{t.Prompt, t.PromptSelections, t.Launcher, t.Model, t.ModelRevision, t.Effort, t.Tier,
		t.PermissionMode, t.MachineID, t.SessionID, t.ExecutionMachineID, t.Cwd, t.Space, t.Facts, t.Report, t.RunIf}
	if own != (assistantwire.ModelBinding{}) {
		fields = append(fields, own)
	}
	b, _ := json.Marshal(fields)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// emptyInputOf is t's empty-answer fingerprint now, with its own model record. When the record cannot be read the
// recorded fingerprint stands, so a store error neither releases nor restarts a streak.
func (c *Component) emptyInputOf(ctx context.Context, t Task) string {
	record, err := c.host.Models().ModelRecord(ctx, "task."+t.ID)
	if err != nil {
		if t.EmptyAnswerInput != "" {
			return t.EmptyAnswerInput
		}
		return t.emptyInput(assistantwire.ModelBinding{})
	}
	return t.emptyInput(record.Binding)
}

// emptyHold says whether t's empty-answer streak holds automatic dispatch back at now, given its current fingerprint
// input: capped during its cooldown, or backing off until EmptyAnswerUntil.
func (t Task) emptyHold(now time.Time, input string) (capped, backoff bool) {
	if t.EmptyAnswerFails <= 0 {
		return false, false
	}
	return schedulebackoff.EmptyHold(t.EmptyAnswerFails, t.EmptyAnswerUntil, t.EmptyAnswerInput, input, now)
}

// emptyHoldOf is t.emptyHold with t's current fingerprint; a task without a streak reads nothing.
func (c *Component) emptyHoldOf(ctx context.Context, t Task, now time.Time) (capped, backoff bool) {
	if t.EmptyAnswerFails <= 0 {
		return false, false
	}
	return t.emptyHold(now, c.emptyInputOf(ctx, t))
}

// nextAfterEmptyHold moves a next-due moment for t's empty-answer streak no earlier than its cooldown or backoff deadline.
func (t Task) nextAfterEmptyHold(next, now time.Time, input string) time.Time {
	if capped, backoff := t.emptyHold(now, input); capped || backoff {
		return schedulebackoff.ClampNext(t.Enabled, next, t.EmptyAnswerUntil, now)
	}
	return next
}

// nextAfterEmptyHoldOf is t.nextAfterEmptyHold with t's current fingerprint; a task without a streak reads nothing.
func (c *Component) nextAfterEmptyHoldOf(ctx context.Context, t Task, next, now time.Time) time.Time {
	if t.EmptyAnswerFails <= 0 {
		return next
	}
	return t.nextAfterEmptyHold(next, now, c.emptyInputOf(ctx, t))
}

// emptyAnswerFailure says whether a failed scheduled turn ended with an empty model answer (#26235): a turn the hub
// marked as having no output, or a direct model call that came back empty. The silent turn the watcher detects itself
// is marked where it is detected.
func emptyAnswerFailure(sess proto.Session, hasSession bool, text string) bool {
	if hasSession && sess.TurnErrorKind == proto.TurnErrorNoOutput {
		return true
	}
	return strings.Contains(text, emptyModelAnswer)
}

// emptyModelAnswer is the error models.Run returns when the model answered with nothing.
const emptyModelAnswer = "model.run: empty answer"

// emptyAnswerOutcome reads back how the record path settled an empty-answer failure of task id's run: the error it
// kept and whether the task's streak reached the cap. text is returned unchanged when the run or task is gone.
func (c *Component) emptyAnswerOutcome(id, runID, text string) (string, bool) {
	sc, err := c.LockedSchedule(context.Background())
	if err != nil {
		return text, false
	}
	defer sc.Mu.Unlock()
	capped := false
	if i := sc.IndexLocked(id); i >= 0 {
		capped, _ = c.emptyHoldOf(context.Background(), sc.Tasks[i], time.Now())
	}
	if !capped {
		return text, false
	}
	if j := slices.IndexFunc(sc.Runs, func(r ScheduleRun) bool { return r.ID == runID }); j >= 0 && sc.Runs[j].Error != "" {
		text = sc.Runs[j].Error
	}
	return text, true
}
