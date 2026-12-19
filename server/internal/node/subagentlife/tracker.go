// Package subagentlife tracks background task and native subagent activity for
// headless Claude processes and terminal retirement guards.
//
//persona:layer library
package subagentlife

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

// SubagentStaleAfter matches node/subagents.go: an unfinished subagent whose
// files have not moved for this long is treated as gone (its parent exited).
const SubagentStaleAfter = 20 * time.Minute

type streamTask struct {
	task       proto.BackgroundTask
	inSnapshot bool
}

// Tracker reconciles Claude Code's background_tasks_changed snapshots with its
// task_started, task_updated, and task_notification lifecycle events so active
// background subagents remain visible and protected even when snapshot events
// are delayed, partial, or omit local_agent entries.
//
// Callers synchronize access (e.g. under assistantProc.mu).
type Tracker struct {
	snapshotSeen bool
	snapshot     []proto.BackgroundTask
	stream       []streamTask
}

// Reset drops all tracked snapshot and stream-lifecycle entries.
func (t *Tracker) Reset() {
	t.snapshotSeen = false
	t.snapshot = nil
	t.stream = nil
}

// ApplySnapshot parses a background_tasks_changed tasks array, reconciles it
// with any stream-tracked tasks, and returns the combined descriptions and
// live task details.
func (t *Tracker) ApplySnapshot(raw json.RawMessage, prev []proto.BackgroundTask, now time.Time) ([]string, []proto.BackgroundTask, error) {
	var event *[]*struct {
		TaskID      proto.BackgroundTaskID `json:"task_id"`
		ID          proto.BackgroundTaskID `json:"id"`
		TaskType    string                 `json:"task_type"`
		Description string                 `json:"description"`
		StartedAt   string                 `json:"started_at"`
	}
	if err := json.Unmarshal(raw, &event); err != nil || event == nil {
		return nil, nil, errors.New("explicit background task list unavailable")
	}
	incoming := make([]proto.BackgroundTask, 0, len(*event))
	seenIDs := make(map[proto.BackgroundTaskID]bool, len(*event))
	for _, item := range *event {
		if item == nil {
			return nil, nil, errors.New("background task entry is not an object")
		}
		id := normalizeTaskID(item.TaskID, item.ID)
		incoming = append(incoming, proto.BackgroundTask{
			ID:          id,
			Kind:        TaskKind(item.TaskType),
			Description: item.Description,
			StartedAt:   parseStartedAt(item.StartedAt),
		})
		if id != "" {
			seenIDs[id] = true
		}
	}
	fillStartTimes(incoming, prev, now)
	t.snapshotSeen = true
	t.snapshot = incoming

	// Keep stream-tracked tasks that either still appear in this snapshot (now
	// marked authoritative via inSnapshot) or never appeared in any snapshot
	// (so a shell-only snapshot cannot wipe out a running background subagent).
	kept := t.stream[:0]
	for _, st := range t.stream {
		if st.task.ID != "" && seenIDs[st.task.ID] {
			st.inSnapshot = true
			kept = append(kept, st)
		} else if !st.inSnapshot {
			kept = append(kept, st)
		}
	}
	t.stream = kept
	tasks, details := t.combine(prev, "")
	return tasks, details, nil
}

// ApplyStreamEvent processes Claude Code system task lifecycle events
// (task_started, task_updated, task_notification). It reports whether the event
// updated the tracked set and whether the resulting inventory changed.
func (t *Tracker) ApplyStreamEvent(subtype string, line []byte, prev []proto.BackgroundTask, now time.Time) (tasks []string, details []proto.BackgroundTask, handled bool, changed bool) {
	switch subtype {
	case "task_started":
		var ev struct {
			TaskID          proto.BackgroundTaskID `json:"task_id"`
			ID              proto.BackgroundTaskID `json:"id"`
			TaskType        string                 `json:"task_type"`
			Description     string                 `json:"description"`
			IsBackgrounded  *bool                  `json:"is_backgrounded"`
			OwnedBySubagent bool                   `json:"owned_by_subagent"`
			StartedAt       string                 `json:"started_at"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.OwnedBySubagent {
			return nil, nil, false, false
		}
		id := normalizeTaskID(ev.TaskID, ev.ID)
		if id == "" {
			return nil, nil, false, false
		}
		kind := TaskKind(ev.TaskType)
		if ev.IsBackgrounded != nil {
			if !*ev.IsBackgrounded {
				return nil, nil, false, false
			}
		} else if kind != proto.BackgroundTaskKindAgent && kind != proto.BackgroundTaskKindWorkflow {
			return nil, nil, false, false
		}
		started := parseStartedAt(ev.StartedAt)
		if started.IsZero() {
			started = existingStartTime(id, ev.Description, t.stream, t.snapshot, prev, now)
		}
		inSnap := hasTaskID(t.snapshot, id)
		t.upsertStream(streamTask{
			task: proto.BackgroundTask{
				ID:          id,
				Kind:        kind,
				Description: ev.Description,
				StartedAt:   started,
			},
			inSnapshot: inSnap,
		})
		tasks, details = t.combine(prev, "")
		return tasks, details, true, !sameTasks(prev, details)

	case "task_updated":
		var ev struct {
			TaskID          proto.BackgroundTaskID `json:"task_id"`
			ID              proto.BackgroundTaskID `json:"id"`
			TaskType        string                 `json:"task_type"`
			Description     string                 `json:"description"`
			OwnedBySubagent bool                   `json:"owned_by_subagent"`
			Patch           struct {
				Status         string `json:"status"`
				Description    string `json:"description"`
				IsBackgrounded *bool  `json:"is_backgrounded"`
			} `json:"patch"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return nil, nil, false, false
		}
		id := normalizeTaskID(ev.TaskID, ev.ID)
		if id == "" {
			return nil, nil, false, false
		}
		if IsTerminalTaskStatus(ev.Patch.Status) {
			if !t.removeByID(id) && (t.snapshotSeen || !hasTaskID(prev, id)) {
				return nil, nil, false, false
			}
			tasks, details = t.combine(prev, id)
			return tasks, details, true, !sameTasks(prev, details)
		}
		if ev.OwnedBySubagent || ev.Patch.IsBackgrounded == nil || !*ev.Patch.IsBackgrounded {
			return nil, nil, false, false
		}
		desc := cmp.Or(ev.Patch.Description, ev.Description)
		kind := TaskKind(ev.TaskType)
		started := existingStartTime(id, desc, t.stream, t.snapshot, prev, now)
		t.upsertStream(streamTask{
			task: proto.BackgroundTask{
				ID:          id,
				Kind:        kind,
				Description: desc,
				StartedAt:   started,
			},
			inSnapshot: hasTaskID(t.snapshot, id),
		})
		tasks, details = t.combine(prev, "")
		return tasks, details, true, !sameTasks(prev, details)

	case "task_notification":
		var ev struct {
			TaskID          proto.BackgroundTaskID `json:"task_id"`
			ID              proto.BackgroundTaskID `json:"id"`
			Status          string                 `json:"status"`
			OwnedBySubagent bool                   `json:"owned_by_subagent"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return nil, nil, false, false
		}
		id := normalizeTaskID(ev.TaskID, ev.ID)
		if id == "" {
			return nil, nil, false, false
		}
		if status := strings.TrimSpace(ev.Status); status != "" && !IsTerminalTaskStatus(status) {
			return nil, nil, false, false
		}
		if !t.removeByID(id) && (t.snapshotSeen || !hasTaskID(prev, id)) {
			return nil, nil, false, false
		}
		tasks, details = t.combine(prev, id)
		return tasks, details, true, !sameTasks(prev, details)
	}
	return nil, nil, false, false
}

func (t *Tracker) upsertStream(next streamTask) {
	for i := range t.stream {
		if t.stream[i].task.ID == next.task.ID {
			if next.task.Description == "" {
				next.task.Description = t.stream[i].task.Description
			}
			if next.task.StartedAt.IsZero() {
				next.task.StartedAt = t.stream[i].task.StartedAt
			}
			next.inSnapshot = next.inSnapshot || t.stream[i].inSnapshot
			t.stream[i] = next
			return
		}
	}
	t.stream = append(t.stream, next)
}

func (t *Tracker) removeByID(id proto.BackgroundTaskID) bool {
	removed := false
	keptStream := t.stream[:0]
	for _, st := range t.stream {
		if st.task.ID == id {
			removed = true
			continue
		}
		keptStream = append(keptStream, st)
	}
	t.stream = keptStream
	keptSnap := t.snapshot[:0]
	for _, st := range t.snapshot {
		if st.ID == id {
			removed = true
			continue
		}
		keptSnap = append(keptSnap, st)
	}
	t.snapshot = keptSnap
	return removed
}

func (t *Tracker) combine(prev []proto.BackgroundTask, removedID proto.BackgroundTaskID) ([]string, []proto.BackgroundTask) {
	var details []proto.BackgroundTask
	seen := map[proto.BackgroundTaskID]bool{}
	base := t.snapshot
	if !t.snapshotSeen {
		base = prev
	}
	for _, item := range base {
		if removedID != "" && item.ID == removedID {
			continue
		}
		if item.ID != "" {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
		}
		details = append(details, item)
	}
	for _, item := range t.stream {
		if item.task.ID != "" && seen[item.task.ID] {
			continue
		}
		if item.task.ID != "" {
			seen[item.task.ID] = true
		}
		details = append(details, item.task)
	}
	tasks := make([]string, len(details))
	for i, d := range details {
		tasks[i] = d.Description
	}
	return tasks, details
}

func normalizeTaskID(taskID, id proto.BackgroundTaskID) proto.BackgroundTaskID {
	return proto.BackgroundTaskID(cmp.Or(strings.TrimSpace(string(taskID)), strings.TrimSpace(string(id))))
}

func parseStartedAt(raw string) time.Time {
	ts := strings.TrimSpace(raw)
	if ts == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

func fillStartTimes(incoming, prev []proto.BackgroundTask, now time.Time) {
	used := make([]bool, len(prev))
	for i := range incoming {
		if !incoming[i].StartedAt.IsZero() {
			continue
		}
		matched := false
		if incoming[i].ID != "" {
			for j, old := range prev {
				if !used[j] && old.ID == incoming[i].ID {
					used[j] = true
					if !old.StartedAt.IsZero() {
						incoming[i].StartedAt = old.StartedAt
					}
					matched = true
					break
				}
			}
		}
		if !matched {
			for j, old := range prev {
				if !used[j] && old.Description == incoming[i].Description {
					used[j] = true
					if !old.StartedAt.IsZero() {
						incoming[i].StartedAt = old.StartedAt
					}
					break
				}
			}
		}
		if incoming[i].StartedAt.IsZero() {
			incoming[i].StartedAt = now
		}
	}
}

func existingStartTime(id proto.BackgroundTaskID, desc string, stream []streamTask, snap, prev []proto.BackgroundTask, now time.Time) time.Time {
	for _, st := range stream {
		if st.task.ID == id && !st.task.StartedAt.IsZero() {
			return st.task.StartedAt
		}
	}
	for _, list := range [][]proto.BackgroundTask{snap, prev} {
		for _, old := range list {
			if old.ID == id && !old.StartedAt.IsZero() {
				return old.StartedAt
			}
		}
	}
	if desc != "" {
		for _, old := range prev {
			if old.Description == desc && !old.StartedAt.IsZero() {
				return old.StartedAt
			}
		}
	}
	return now
}

func hasTaskID(list []proto.BackgroundTask, id proto.BackgroundTaskID) bool {
	for _, item := range list {
		if item.ID == id {
			return true
		}
	}
	return false
}

func sameTasks(a, b []proto.BackgroundTask) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Kind != b[i].Kind || a[i].Description != b[i].Description {
			return false
		}
	}
	return true
}

// IsTerminalTaskStatus reports whether a Claude Code task status denotes completion.
func IsTerminalTaskStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "failed", "stopped", "killed", "cancelled", "canceled", "errored", "error":
		return true
	default:
		return false
	}
}

// TaskKind classifies a runtime task_type string into a BackgroundTaskKind.
func TaskKind(taskType string) proto.BackgroundTaskKind {
	switch t := strings.ToLower(strings.TrimSpace(taskType)); {
	case strings.Contains(t, "monitor"):
		return proto.BackgroundTaskKindMonitor
	case strings.Contains(t, "workflow"):
		return proto.BackgroundTaskKindWorkflow
	case strings.Contains(t, "agent"), strings.Contains(t, "teammate"):
		return proto.BackgroundTaskKindAgent
	default:
		return proto.BackgroundTaskKindShell
	}
}

// TruncateDescription normalizes whitespace and caps a task description at maxRunes.
func TruncateDescription(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// MergeDetails preserves earlier start times for still-running tasks matched by description.
func MergeDetails(prev []proto.BackgroundTask, tasks []string, now time.Time) []proto.BackgroundTask {
	if len(tasks) == 0 {
		return nil
	}
	used := make([]bool, len(prev))
	out := make([]proto.BackgroundTask, 0, len(tasks))
	for _, desc := range tasks {
		started := now
		for i, old := range prev {
			if !used[i] && old.Description == desc {
				used[i] = true
				if !old.StartedAt.IsZero() {
					started = old.StartedAt
				}
				break
			}
		}
		out = append(out, proto.BackgroundTask{
			Kind:        proto.BackgroundTaskKindShell,
			Description: desc,
			StartedAt:   started,
		})
	}
	return out
}

// MergeLive adds running tasks reported by a live assistant process to
// s.Background when not already represented by transcript tasks, running native
// subagents, or running workflows.
func MergeLive(s *proto.Session, live []proto.BackgroundTask, maxDescRunes int) {
	if s == nil || len(live) == 0 {
		return
	}
	seenID := make(map[proto.BackgroundTaskID]bool, len(s.Background))
	seenDesc := make(map[string]int, len(s.Background))
	for _, b := range s.Background {
		if b.ID != "" {
			seenID[b.ID] = true
		}
		if d := strings.TrimSpace(b.Description); d != "" {
			seenDesc[d]++
		}
	}
	for _, lt := range live {
		if lt.ID != "" && seenID[lt.ID] {
			continue
		}
		kind := cmp.Or(lt.Kind, proto.BackgroundTaskKindShell)
		if kind == proto.BackgroundTaskKindAgent && HasRunningSubagent(s.Subagents) ||
			kind == proto.BackgroundTaskKindWorkflow && HasRunningWorkflow(s.Workflows) {
			continue
		}
		d := strings.TrimSpace(lt.Description)
		if lt.ID == "" && d != "" && seenDesc[d] > 0 {
			seenDesc[d]--
			continue
		}
		if lt.ID != "" {
			seenID[lt.ID] = true
		}
		s.Background = append(s.Background, proto.BackgroundTask{
			ID:          lt.ID,
			Kind:        kind,
			Description: TruncateDescription(lt.Description, maxDescRunes),
			StartedAt:   lt.StartedAt,
		})
	}
}

// HasRunningSubagent reports whether any native subagent entry is still running.
func HasRunningSubagent(agents []proto.Subagent) bool {
	return slices.ContainsFunc(agents, func(a proto.Subagent) bool { return a.Running })
}

// HasRunningWorkflow reports whether any native workflow entry is still running.
func HasRunningWorkflow(flows []proto.Workflow) bool {
	return slices.ContainsFunc(flows, func(w proto.Workflow) bool {
		return w.Running || w.Status == proto.WorkflowRunning
	})
}

// HasActiveBackgroundWork reports whether s has active background tasks,
// running native subagents, or running workflows.
func HasActiveBackgroundWork(s proto.Session) bool {
	return len(s.Background) > 0 || HasRunningSubagent(s.Subagents) || HasRunningWorkflow(s.Workflows)
}

// HasRunningSubagentOnDisk scans a Claude session's subagents directory for any
// unfinished, non-stale agent-*.meta.json entry that the parent transcript has
// not already recorded as ended.
func HasRunningSubagentOnDisk(dir string, now time.Time, ended func(id, toolUseID string) bool) bool {
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".meta.json")
		if id == "" {
			continue
		}
		metaPath := filepath.Join(dir, name)
		metaInfo, err := entry.Info()
		if err != nil || !metaInfo.Mode().IsRegular() || metaInfo.Size() > 64<<10 {
			continue
		}
		latest := metaInfo.ModTime()
		if jpInfo, err := os.Stat(filepath.Join(dir, "agent-"+id+".jsonl")); err == nil && jpInfo.ModTime().After(latest) {
			latest = jpInfo.ModTime()
		}
		if now.Sub(latest) >= SubagentStaleAfter {
			continue
		}
		f, err := os.Open(metaPath)
		if err != nil {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(f, 64<<10))
		_ = f.Close()
		if readErr != nil {
			continue
		}
		var meta struct {
			Finished  bool   `json:"finished"`
			ToolUseID string `json:"toolUseId"`
		}
		if json.Unmarshal(data, &meta) != nil || meta.Finished {
			continue
		}
		if ended != nil && ended(id, meta.ToolUseID) {
			continue
		}
		return true
	}
	return false
}
