package subagentlife_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/subagentlife"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTrackerTaskStartedAndNotificationWithoutSnapshot(t *testing.T) {
	var tr subagentlife.Tracker
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	start1 := []byte(`{"type":"system","subtype":"task_started","task_id":"ag1","task_type":"local_agent","description":"review api","is_backgrounded":true}`)
	tasks, details, handled, changed := tr.ApplyStreamEvent("task_started", start1, nil, t0)
	if !handled || !changed || !slices.Equal(tasks, []string{"review api"}) {
		t.Fatalf("after task_started 1: handled=%v changed=%v tasks=%v", handled, changed, tasks)
	}
	if len(details) != 1 || details[0].ID != "ag1" || details[0].Kind != proto.BackgroundTaskKindAgent {
		t.Fatalf("details 1 = %+v", details)
	}

	start2 := []byte(`{"type":"system","subtype":"task_started","task_id":"ag2","task_type":"local_agent","description":"review storage","is_backgrounded":true}`)
	tasks, details, handled, changed = tr.ApplyStreamEvent("task_started", start2, details, t0.Add(time.Second))
	if !handled || !changed || !slices.Equal(tasks, []string{"review api", "review storage"}) {
		t.Fatalf("after task_started 2: handled=%v changed=%v tasks=%v", handled, changed, tasks)
	}

	done1 := []byte(`{"type":"system","subtype":"task_notification","task_id":"ag1","status":"completed"}`)
	tasks, details, handled, changed = tr.ApplyStreamEvent("task_notification", done1, details, t0.Add(2*time.Second))
	if !handled || !changed || !slices.Equal(tasks, []string{"review storage"}) {
		t.Fatalf("after task_notification 1: handled=%v changed=%v tasks=%v", handled, changed, tasks)
	}

	done2 := []byte(`{"type":"system","subtype":"task_updated","task_id":"ag2","patch":{"status":"completed"}}`)
	tasks, details, handled, changed = tr.ApplyStreamEvent("task_updated", done2, details, t0.Add(3*time.Second))
	if !handled || !changed || len(tasks) != 0 || len(details) != 0 {
		t.Fatalf("after task_updated 2: handled=%v changed=%v tasks=%v details=%+v", handled, changed, tasks, details)
	}
}

func TestTrackerShellOnlySnapshotPreservesStreamSubagent(t *testing.T) {
	var tr subagentlife.Tracker
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	start := []byte(`{"type":"system","subtype":"task_started","task_id":"ag1","task_type":"local_agent","description":"parallel review","is_backgrounded":true}`)
	tasks, details, handled, _ := tr.ApplyStreamEvent("task_started", start, nil, t0)
	if !handled || len(tasks) != 1 {
		t.Fatalf("task_started failed: handled=%v tasks=%v", handled, tasks)
	}

	// A background_tasks_changed snapshot that only reports shells (empty list)
	// must NOT erase a stream-tracked subagent that never appeared in any snapshot.
	tasks, details, err := tr.ApplySnapshot(json.RawMessage(`[]`), details, t0.Add(time.Second))
	if err != nil {
		t.Fatalf("ApplySnapshot empty: %v", err)
	}
	if !slices.Equal(tasks, []string{"parallel review"}) || len(details) != 1 || details[0].ID != "ag1" {
		t.Fatalf("shell-only empty snapshot erased stream subagent: tasks=%v details=%+v", tasks, details)
	}

	// A snapshot with a background shell keeps both the shell and the stream subagent.
	tasks, details, err = tr.ApplySnapshot(json.RawMessage(`[{"task_id":"sh1","task_type":"local_bash","description":"go test"}]`), details, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("ApplySnapshot shell: %v", err)
	}
	if !slices.Equal(tasks, []string{"go test", "parallel review"}) {
		t.Fatalf("combined tasks = %v, want shell + subagent", tasks)
	}

	// Shell ends via empty snapshot; stream subagent still stays protected until its notification.
	tasks, details, err = tr.ApplySnapshot(json.RawMessage(`[]`), details, t0.Add(3*time.Second))
	if err != nil {
		t.Fatalf("ApplySnapshot empty 2: %v", err)
	}
	if !slices.Equal(tasks, []string{"parallel review"}) {
		t.Fatalf("after shell ended, tasks = %v, want [parallel review]", tasks)
	}

	// Notification clears the stream subagent cleanly.
	done := []byte(`{"type":"system","subtype":"task_notification","task_id":"ag1","status":"completed"}`)
	tasks, details, handled, changed := tr.ApplyStreamEvent("task_notification", done, details, t0.Add(4*time.Second))
	if !handled || !changed || len(tasks) != 0 || len(details) != 0 {
		t.Fatalf("after notification: handled=%v changed=%v tasks=%v", handled, changed, tasks)
	}
}

func TestTrackerSnapshotClearsSubagentPreviouslySeenInSnapshot(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	snapWith := json.RawMessage(`[{"task_id":"ag1","task_type":"local_agent","description":"worker 1"}]`)
	startEv := []byte(`{"type":"system","subtype":"task_started","task_id":"ag1","task_type":"local_agent","description":"worker 1","is_backgrounded":true}`)

	for _, order := range []string{"snapshot_then_started", "started_then_snapshot"} {
		t.Run(order, func(t *testing.T) {
			var tr subagentlife.Tracker
			var details []proto.BackgroundTask
			var err error
			if order == "snapshot_then_started" {
				_, details, err = tr.ApplySnapshot(snapWith, details, t0)
				if err != nil {
					t.Fatal(err)
				}
				_, details, _, _ = tr.ApplyStreamEvent("task_started", startEv, details, t0.Add(time.Millisecond))
			} else {
				_, details, _, _ = tr.ApplyStreamEvent("task_started", startEv, details, t0)
				_, details, err = tr.ApplySnapshot(snapWith, details, t0.Add(time.Millisecond))
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(details) != 1 || details[0].ID != "ag1" {
				t.Fatalf("expected deduplicated single task, got %+v", details)
			}
			// Because ag1 was seen in background_tasks_changed, an empty snapshot
			// authoritatively clears it even if task_notification was never emitted.
			tasks, details, err := tr.ApplySnapshot(json.RawMessage(`[]`), details, t0.Add(time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if len(tasks) != 0 || len(details) != 0 {
				t.Fatalf("expected empty inventory after snapshot cleared ag1, got tasks=%v details=%+v", tasks, details)
			}
		})
	}
}

func TestTrackerIgnoresSubagentOwnedAndForegroundTasks(t *testing.T) {
	var tr subagentlife.Tracker
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	// Subagent's own foreground Bash command (observed in live Claude Code 2.1.332).
	subBash := []byte(`{"type":"system","subtype":"task_started","task_id":"b1","owned_by_subagent":true,"is_backgrounded":false,"task_type":"local_bash","description":"sleep 3"}`)
	if _, _, handled, _ := tr.ApplyStreamEvent("task_started", subBash, nil, t0); handled {
		t.Fatal("subagent-owned task must not be tracked as a top-level background task")
	}

	// Explicit foreground task on parent.
	fgTask := []byte(`{"type":"system","subtype":"task_started","task_id":"b2","is_backgrounded":false,"task_type":"local_agent","description":"fg"}`)
	if _, _, handled, _ := tr.ApplyStreamEvent("task_started", fgTask, nil, t0); handled {
		t.Fatal("explicit foreground task must not be tracked")
	}

	// Foreground task later promoted to background via task_updated.
	promoted := []byte(`{"type":"system","subtype":"task_updated","task_id":"b2","task_type":"local_agent","patch":{"is_backgrounded":true,"description":"promoted worker"}}`)
	tasks, details, handled, changed := tr.ApplyStreamEvent("task_updated", promoted, nil, t0.Add(time.Second))
	if !handled || !changed || !slices.Equal(tasks, []string{"promoted worker"}) || len(details) != 1 || details[0].ID != "b2" {
		t.Fatalf("promoted task = handled:%v changed:%v tasks:%v details:%+v", handled, changed, tasks, details)
	}

	// Subagent-owned completion notification for an untracked task is a no-op.
	subDone := []byte(`{"type":"system","subtype":"task_notification","task_id":"b1","owned_by_subagent":true,"status":"completed"}`)
	if _, _, handled, _ := tr.ApplyStreamEvent("task_notification", subDone, details, t0.Add(2*time.Second)); handled {
		t.Fatal("untracked subagent-owned notification should be a no-op")
	}
}

func TestHasRunningSubagentOnDisk(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	if subagentlife.HasRunningSubagentOnDisk(dir, now, nil) {
		t.Fatal("empty dir reported running subagent")
	}

	// Unfinished meta even before .jsonl exists must be detected as running.
	metaPath := filepath.Join(dir, "agent-sub1.meta.json")
	if err := os.WriteFile(metaPath, []byte(`{"agentType":"general-purpose","description":"worker","toolUseId":"tu_1","requestShape":"background"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !subagentlife.HasRunningSubagentOnDisk(dir, now, nil) {
		t.Fatal("expected unfinished recent subagent meta to report running")
	}

	// Parent transcript already recorded subagent completion -> not running.
	if subagentlife.HasRunningSubagentOnDisk(dir, now, func(id, toolUseID string) bool {
		return id == "sub1" && toolUseID == "tu_1"
	}) {
		t.Fatal("subagent marked ended in transcript should not report running")
	}

	// Stale unfinished meta (> 20m old) -> treated as gone (never wedges).
	old := now.Add(-subagentlife.SubagentStaleAfter - time.Minute)
	if err := os.Chtimes(metaPath, old, old); err != nil {
		t.Fatal(err)
	}
	if subagentlife.HasRunningSubagentOnDisk(dir, now, nil) {
		t.Fatal("stale unfinished meta should not report running")
	}

	// Fresh .jsonl activity keeps an older meta file alive.
	jsonlPath := filepath.Join(dir, "agent-sub1.jsonl")
	if err := os.WriteFile(jsonlPath, []byte(`{"type":"assistant"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !subagentlife.HasRunningSubagentOnDisk(dir, now, nil) {
		t.Fatal("subagent with recent .jsonl activity should report running")
	}

	// Finished meta -> not running.
	if err := os.WriteFile(metaPath, []byte(`{"agentType":"general-purpose","finished":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if subagentlife.HasRunningSubagentOnDisk(dir, now, nil) {
		t.Fatal("finished subagent should not report running")
	}
}
