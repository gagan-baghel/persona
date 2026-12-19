package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The schedule's half of the settings compare-and-swap (shared.go copies the helpers it shares with the relay's half,
// which the root's state_cas.go keeps; mergeJSONObject and settingBatchRevisionCAS, which only the schedule uses, are
// here): the tasks, the run history and the failure notices are saved by row revision, and a conflict re-reads the
// row and replays only what this writer changed.

var ErrScheduleCASConflict = errors.New("schedule update kept conflicting")

// settingBatchRevisionCAS extends settingRevisionCAS with atomic multi-key revision-checked writes.
type settingBatchRevisionCAS interface {
	settingRevisionCAS
	CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error)
}

func (c *Component) verifyDispatchLocked(ctx context.Context, dispatch *scheduledDispatchTracker) error {
	c.delayedMu.Lock()
	defer c.delayedMu.Unlock()
	return c.sched.verifyDispatch(ctx, c.store(), dispatch)
}

func (c *Component) admitDueLocked(ctx context.Context, sc *Schedule, batch dueBatch, now time.Time) ([]DelayedWait, error) {
	store := c.store()
	if sc.writerEpoch != writerEpoch(store) {
		return nil, db.ErrWriterLeaseLost
	}
	if len(batch.due) == 0 || store == nil {
		return nil, c.SaveScheduleLocked(sc, batch.tasks, batch.ownerSkips)
	}
	ready := c.scheduleNow().UTC()
	pending := make([]DelayedWait, len(batch.due))
	for index, item := range batch.due {
		pending[index] = NewScheduledDispatchWait(item.t, item.due, now, ready)
		pending[index].Dispatch.RunManual = item.manual
	}
	if cas, ok := store.(admissionStore); ok {
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		c.delayedMu.Lock()
		err := sc.commitDue(writeCtx, cas, batch, pending)
		c.delayedMu.Unlock()
		if err != nil {
			c.host.ObserveStoreWriteErr(err)
		}
		return pending, err
	}
	if err := c.PersistScheduledDispatches(ctx, pending); err != nil {
		return nil, err
	}
	if err := c.SaveScheduleLocked(sc, batch.tasks, batch.ownerSkips); err != nil {
		if cleanupErr := c.cancelUnclaimedScheduledDispatches(context.Background(), pending); cleanupErr != nil {
			c.logf("clean up uncommitted scheduled dispatches: %v", cleanupErr)
		}
		return nil, err
	}
	return pending, nil
}

// mergeJSONObject applies only the JSON fields changed from base to target onto fresh.
// Unchanged fields keep fresh's values so two concurrent writers modifying different fields preserve both.
func mergeJSONObject[T any](base, target, fresh T) T {
	var baseMap, targetMap, freshMap map[string]json.RawMessage
	if err := json.Unmarshal(marshalCanonicalJSON(base), &baseMap); err != nil {
		return target
	}
	if err := json.Unmarshal(marshalCanonicalJSON(target), &targetMap); err != nil {
		return target
	}
	if err := json.Unmarshal(marshalCanonicalJSON(fresh), &freshMap); err != nil {
		return target
	}
	if freshMap == nil {
		freshMap = map[string]json.RawMessage{}
	}
	for k, bv := range baseMap {
		tv, ok := targetMap[k]
		if !ok {
			delete(freshMap, k)
		} else if !bytes.Equal(bv, tv) {
			freshMap[k] = tv
		}
	}
	for k, tv := range targetMap {
		if _, existed := baseMap[k]; !existed {
			freshMap[k] = tv
		}
	}
	mergedRaw, err := json.Marshal(freshMap)
	if err != nil {
		return target
	}
	var out T
	if err := json.Unmarshal(mergedRaw, &out); err != nil {
		return target
	}
	return out
}

func cloneTasks(in []Task) []Task {
	if in == nil {
		return []Task{}
	}
	out := cloneViaJSON(in)
	if out == nil {
		return []Task{}
	}
	return out
}

func cloneRuns(in []ScheduleRun) []ScheduleRun {
	if in == nil {
		return []ScheduleRun{}
	}
	out := cloneViaJSON(in)
	if out == nil {
		return []ScheduleRun{}
	}
	return out
}

func cloneFailureNoticeBook(in failureNoticeBook) failureNoticeBook {
	out := cloneViaJSON(in)
	out.init()
	return out
}

// mergeTasksDelta replays the diff (base -> target) onto fresh without clobbering unrelated tasks
// added, edited, or deleted by another writer.
func mergeTasksDelta(base, target, fresh []Task) []Task {
	baseByID := make(map[string]Task, len(base))
	for _, t := range base {
		baseByID[t.ID] = t
	}
	targetByID := make(map[string]Task, len(target))
	for _, t := range target {
		targetByID[t.ID] = t
	}
	deleted := map[string]bool{}
	for id := range baseByID {
		if _, ok := targetByID[id]; !ok {
			deleted[id] = true
		}
	}
	out := make([]Task, 0, len(fresh)+len(target))
	seen := make(map[string]bool, len(fresh)+len(target))
	for _, ft := range fresh {
		if deleted[ft.ID] {
			continue
		}
		seen[ft.ID] = true
		bt, hadBase := baseByID[ft.ID]
		tt, hasTarget := targetByID[ft.ID]
		switch {
		case hasTarget && hadBase && !settingJSONEqual(bt, tt):
			if settingJSONEqual(bt, ft) {
				out = append(out, tt)
			} else {
				merged := mergeJSONObject(bt, tt, ft)
				// Never regress LastRun/status markers backwards if another writer already recorded a newer run.
				if ft.LastRun.After(merged.LastRun) || ft.StatusRun.Equal(merged.StatusRun) && phaseOvertaken(bt.LastPhase, tt.LastPhase, ft.LastPhase) {
					merged.LastRun = ft.LastRun
					merged.StatusRun = ft.StatusRun
					merged.LastStatus = ft.LastStatus
					merged.LastPhase = ft.LastPhase
					merged.LastError = ft.LastError
					if ft.LastSessionID != "" {
						merged.LastSessionID = ft.LastSessionID
					}
				}
				out = append(out, merged)
			}
		case hasTarget && !hadBase:
			out = append(out, tt)
		default:
			out = append(out, ft)
		}
	}
	for _, tt := range target {
		if _, hadBase := baseByID[tt.ID]; !hadBase && !seen[tt.ID] {
			out = append(out, tt)
			seen[tt.ID] = true
		}
	}
	return out
}

// mergeRunsDelta replays newly added and modified ScheduleRun entries from (base -> target) onto fresh
// and trims according to tasks, preserving runs recorded concurrently by another writer.
func mergeRunsDelta(base, target, fresh []ScheduleRun, tasks []Task) []ScheduleRun {
	baseByID := make(map[string]ScheduleRun, len(base))
	for _, r := range base {
		baseByID[r.ID] = r
	}
	targetByID := make(map[string]ScheduleRun, len(target))
	for _, r := range target {
		targetByID[r.ID] = r
	}
	out := make([]ScheduleRun, 0, len(fresh)+len(target))
	seen := make(map[string]bool, len(fresh)+len(target))
	for _, fr := range fresh {
		seen[fr.ID] = true
		br, hadBase := baseByID[fr.ID]
		tr, hasTarget := targetByID[fr.ID]
		if hasTarget && hadBase && !settingJSONEqual(br, tr) {
			if phaseOvertaken(br.Phase, tr.Phase, fr.Phase) {
				out = append(out, fr)
				continue
			}
			if settingJSONEqual(br, fr) {
				out = append(out, tr)
			} else {
				out = append(out, mergeJSONObject(br, tr, fr))
			}
			continue
		}
		out = append(out, fr)
	}
	for _, tr := range target {
		if _, hadBase := baseByID[tr.ID]; !hadBase && !seen[tr.ID] {
			out = append(out, tr)
			seen[tr.ID] = true
		}
	}
	return trimRuns(out, tasks)
}

func mergeFailureNoticeBookDelta(base, target, fresh failureNoticeBook) failureNoticeBook {
	out := failureNoticeBook{
		Sequences: mergeMapDelta(base.Sequences, target.Sequences, fresh.Sequences),
		Outcomes:  mergeMapDelta(base.Outcomes, target.Outcomes, fresh.Outcomes),
		Settled:   mergeMapDelta(base.Settled, target.Settled, fresh.Settled),
	}
	out.init()
	return out
}

// saveRunsLocked persists sc.runs using row-revision CAS with conflict re-read and replay when supported.
// Caller must hold sc.mu.
func (c *Component) saveRunsLocked(ctx context.Context, sc *Schedule) error {
	st := c.host.Store()
	if st == nil {
		return nil
	}
	cas, ok := st.(settingRevisionCAS)
	if !ok {
		err := st.PutSetting(ctx, RunsKey, sc.Runs)
		c.host.ObserveStoreWriteErr(err)
		return err
	}
	base := sc.persistedRuns
	target := cloneRuns(sc.Runs)
	cur := target
	for range maxSettingCASAttempts {
		newRev, saved, err := cas.CompareSettingRevision(ctx, RunsKey, sc.runsRev, cur)
		if err != nil {
			c.host.ObserveStoreWriteErr(err)
			return err
		}
		if saved {
			sc.runsRev = newRev
			sc.Runs = cur
			sc.persistedRuns = cloneRuns(cur)
			return nil
		}
		var fresh []ScheduleRun
		freshRev, _, err := cas.SettingWithRevision(ctx, RunsKey, &fresh)
		if err != nil {
			return err
		}
		cur = mergeRunsDelta(base, target, fresh, sc.Tasks)
		sc.runsRev = freshRev
	}
	return ErrScheduleCASConflict
}

func wrapScheduleSaveErr(err error) error {
	if errors.Is(err, db.ErrWriterLeaseLost) {
		return errors.Join(ErrScheduleSave, err)
	}
	return ErrScheduleSave
}

// saveTasksAndRunsCASLocked persists tasks (and optionally addedRuns atomically) via row-revision CAS,
// re-reading and replaying the diff on revision conflict. Caller must hold sc.mu.
func (c *Component) saveTasksAndRunsCASLocked(ctx context.Context, sc *Schedule, cas settingRevisionCAS, tasks []Task, addedRuns []ScheduleRun, includeRuns bool) error {
	baseTasks := sc.persistedTasks
	targetTasks := cloneTasks(tasks)
	curTasks := targetTasks
	if includeRuns {
		batch, ok := cas.(settingBatchRevisionCAS)
		if !ok {
			return ErrScheduleSave
		}
		baseRuns := sc.persistedRuns
		targetRuns := trimRuns(append(slices.Clone(sc.Runs), addedRuns...), curTasks)
		curRuns := cloneRuns(targetRuns)
		for range maxSettingCASAttempts {
			revs, saved, err := batch.CompareSettingsRevisions(ctx,
				map[string]int64{TasksKey: sc.tasksRev, RunsKey: sc.runsRev},
				map[string]any{TasksKey: curTasks, RunsKey: curRuns})
			if err != nil {
				c.host.ObserveStoreWriteErr(err)
				c.host.Logf("save tasks and intentional skips: %v", err)
				return wrapScheduleSaveErr(err)
			}
			if saved {
				sc.tasksRev = revs[TasksKey]
				sc.runsRev = revs[RunsKey]
				sc.acceptTasks(curTasks)
				sc.Runs = curRuns
				sc.persistedRuns = cloneRuns(curRuns)
				return nil
			}
			var freshTasks []Task
			freshTasksRev, _, err := cas.SettingWithRevision(ctx, TasksKey, &freshTasks)
			if err != nil {
				c.host.Logf("reload tasks after conflict: %v", err)
				return ErrScheduleSave
			}
			var freshRuns []ScheduleRun
			freshRunsRev, _, err := cas.SettingWithRevision(ctx, RunsKey, &freshRuns)
			if err != nil {
				c.host.Logf("reload schedule runs after conflict: %v", err)
				return ErrScheduleSave
			}
			curTasks = mergeTasksDelta(baseTasks, targetTasks, freshTasks)
			curRuns = mergeRunsDelta(baseRuns, targetRuns, freshRuns, curTasks)
			sc.tasksRev = freshTasksRev
			sc.runsRev = freshRunsRev
		}
		return ErrScheduleSave
	}

	for range maxSettingCASAttempts {
		newRev, saved, err := cas.CompareSettingRevision(ctx, TasksKey, sc.tasksRev, curTasks)
		if err != nil {
			c.host.ObserveStoreWriteErr(err)
			c.host.Logf("save tasks: %v", err)
			return wrapScheduleSaveErr(err)
		}
		if saved {
			sc.tasksRev = newRev
			sc.acceptTasks(curTasks)
			return nil
		}
		var freshTasks []Task
		freshRev, _, err := cas.SettingWithRevision(ctx, TasksKey, &freshTasks)
		if err != nil {
			c.host.Logf("reload tasks after conflict: %v", err)
			return ErrScheduleSave
		}
		curTasks = mergeTasksDelta(baseTasks, targetTasks, freshTasks)
		sc.tasksRev = freshRev
	}
	return ErrScheduleSave
}
