package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func appendMetaTestLine(t *testing.T, path, line string) {
	t.Helper()
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(fh, line); err != nil {
		_ = fh.Close()
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
}

func workflowLaunchLine(seq int) string {
	return fmt.Sprintf(
		`{"type":"user","uuid":"wf-res-%d","timestamp":"2026-01-01T00:00:%02dZ","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu-wf-%d","content":"Workflow launched in background. Task ID: wf%d\nSummary: run %d\nScript file: /tmp/script-%d.js\nRun ID: wf_run%d"}]}}`,
		seq, seq%60, seq, seq, seq, seq, seq,
	)
}

func workflowDoneLine(seq int) string {
	return fmt.Sprintf(
		`{"type":"user","uuid":"wf-done-%d","timestamp":"2026-01-01T00:01:%02dZ","message":{"role":"user","content":"<task-notification><task-id>wf%d</task-id><status>completed</status><summary>done</summary></task-notification>"}}`,
		seq, seq%60, seq,
	)
}

func TestFileMetaSnapshotIsolatedFromSubsequentRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta-snapshot.jsonl")
	appendMetaTestLine(t, path, `{"type":"user","uuid":"u1","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"Start work"}}`)
	appendMetaTestLine(t, path, `{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"Let me check."}]}}`)
	appendMetaTestLine(t, path, workflowLaunchLine(1))

	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	snap := f.Meta()
	if len(snap.WorkflowScripts) != 1 || snap.WorkflowScripts["wf_run1"] != "/tmp/script-1.js" {
		t.Fatalf("initial WorkflowScripts = %v", snap.WorkflowScripts)
	}
	if len(snap.Workflows) != 1 || snap.Workflows[0].Status != proto.WorkflowRunning || !snap.Workflows[0].Running {
		t.Fatalf("initial Workflows = %+v", snap.Workflows)
	}
	if len(snap.turnParts) != 1 || snap.turnParts[0].BeforeTool {
		t.Fatalf("initial turnParts = %+v", snap.turnParts)
	}

	// Append mutations that update WorkflowScripts, Workflows[0], and turnParts[0] in place on f.meta.
	appendMetaTestLine(t, path, workflowLaunchLine(2))
	appendMetaTestLine(t, path, workflowDoneLine(1))
	appendMetaTestLine(t, path, `{"type":"assistant","uuid":"a2","parentUuid":"a1","timestamp":"2026-01-01T00:00:05Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu-read-1","name":"Read","input":{"file_path":"a.go"}}]}}`)
	if _, err := f.Refresh(); err != nil {
		t.Fatalf("second Refresh: %v", err)
	}

	if len(snap.WorkflowScripts) != 1 || snap.WorkflowScripts["wf_run2"] != "" {
		t.Fatalf("snapshot WorkflowScripts mutated by subsequent Refresh: %v", snap.WorkflowScripts)
	}
	if snap.Workflows[0].Status != proto.WorkflowRunning || !snap.Workflows[0].Running {
		t.Fatalf("snapshot Workflows[0] mutated by subsequent Refresh: %+v", snap.Workflows[0])
	}
	if snap.turnParts[0].BeforeTool {
		t.Fatalf("snapshot turnParts[0] mutated by subsequent Refresh: %+v", snap.turnParts[0])
	}
}

func TestFileMetaConcurrentWithRefreshHasNoRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta-race.jsonl")
	appendMetaTestLine(t, path, `{"type":"user","uuid":"u0","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"Start"}}`)
	appendMetaTestLine(t, path, `{"type":"assistant","uuid":"a0","parentUuid":"u0","timestamp":"2026-01-01T00:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"Working on it."}]}}`)
	appendMetaTestLine(t, path, workflowLaunchLine(1))

	f := NewFile(path)
	if _, err := f.Refresh(); err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				m := f.Meta()
				for k, v := range m.WorkflowScripts {
					_ = k + v
				}
				for _, w := range m.Workflows {
					_ = w.Status
				}
				for _, b := range m.Background {
					_ = b.OutputFile
				}
				_ = m.TurnAnswer()
				_ = m.BackgroundPending()
				_ = m.PlanPending()
				_, _ = json.Marshal(m)
			}
		}()
	}

	for i := 2; i <= 40; i++ {
		appendMetaTestLine(t, path, workflowLaunchLine(i))
		appendMetaTestLine(t, path, workflowDoneLine(i-1))
		appendMetaTestLine(t, path, fmt.Sprintf(
			`{"type":"assistant","uuid":"tool-%d","timestamp":"2026-01-01T00:02:%02dZ","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu-%d","name":"Read","input":{"file_path":"f%d.go"}}]}}`,
			i, i%60, i, i,
		))
		if _, err := f.Refresh(); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("Refresh %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
}
