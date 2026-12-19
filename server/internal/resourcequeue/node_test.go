//go:build linux || darwin

package resourcequeue

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/nwverse/persona/server/internal/procinfo"
)

// Use the child's actual parent and OS start mark. The test process owns
// exactly its children and reports a confirmed exit only after Wait.
func TestLaneProcessOwnershipAndExit(t *testing.T) {
	child := exec.CommandContext(t.Context(), "cat")
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.ProcessState == nil {
			_ = stdin.Close()
			_ = child.Wait()
		}
	})
	probe := func(session, start string) (any, error) {
		params, _ := json.Marshal(map[string]any{"session_id": session, "pid": child.Process.Pid, "start": start})
		return ProbeProcess(params, func(pid int) string {
			parent, err := procinfo.Parent(pid)
			if err == nil && parent == os.Getpid() {
				return "caller"
			}
			return ""
		}, func(pid int, _ string) bool {
			return pid == child.Process.Pid && child.ProcessState != nil
		})
	}
	if _, err := probe("other", ""); err == nil {
		t.Fatal("bound another session's process")
	}
	bound, err := probe("caller", "")
	if err != nil {
		t.Fatal(err)
	}
	start := bound.(map[string]string)["start"]
	if start == "" || start != procinfo.StartMark(child.Process.Pid) {
		t.Fatalf("process mark: %q", start)
	}
	if live, err := probe("caller", start); err != nil || live.(map[string]string)["start"] != start {
		t.Fatalf("live child: %v %v", live, err)
	}
	if reused, err := probe("caller", "old-mark"); err != nil || !reused.(map[string]bool)["gone"] {
		t.Fatalf("pid reuse: %v %v", reused, err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if exited, err := probe("caller", start); err != nil || !exited.(map[string]bool)["gone"] {
		t.Fatalf("exited child: %v %v", exited, err)
	}
}
