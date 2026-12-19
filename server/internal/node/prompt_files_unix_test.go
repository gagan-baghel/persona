//go:build unix

package node

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestPromptFilesLocalBuiltinAgyUnixGuards(t *testing.T) {
	t.Run("builtinAgyPID lineage mismatch and zero peer pid refused", func(t *testing.T) {
		if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			t.Skip("builtinAgyPID lineage check applies to linux and darwin")
		}
		n, hub := runtimeNode(t)
		n.machineID = "box"
		assistantHub(hub)
		host, _ := dialBuiltinAgyForPromptFiles(t, n, "pid-lineage-inst", nil)

		cwd := resolved(t, t.TempDir())
		writeFile(t, filepath.Join(cwd, "notes.txt"), "data")
		sel := fmt.Sprintf(`<persona-context kind="file" path="notes.txt" machine="%s" cwd="%s" launcher="agy" runtime="">Notes</persona-context>`, n.machineID, cwd)

		rt := n.assistantRuntime("agy")
		if rt == nil {
			t.Fatal("expected connected builtin agy runtime")
		}
		// Set spawned builtinAgyPID to an unrelated high PID (not self and not an ancestor of peer).
		n.runtimeHost.agy().mu.Lock()
		n.runtimeHost.agy().pid = 99999999
		n.runtimeHost.agy().mu.Unlock()

		wantUnsupported := i18n.T(i18n.Default, "assistant-schedule.file_runtime_unsupported")
		for _, tc := range []struct {
			name    string
			peerPID int
		}{
			{"peer PID mismatch (non-descendant)", os.Getpid()},
			{"peer PID zero when spawned PID is set", 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt.mu.Lock()
				rt.pid = tc.peerPID
				rt.mu.Unlock()

				_, err := nodeCall(t, n, "assistant.content", map[string]any{"cwd": cwd, "launcher": "agy", "text": sel})
				r := assertFileRefusalDelivery(t, err)
				if !strings.Contains(r.Message, wantUnsupported) {
					t.Fatalf("content: got %q, want %q", r.Message, wantUnsupported)
				}
				_, err = nodeCall(t, n, "assistant.send", map[string]any{"cwd": cwd, "launcher": "agy", "text": sel, "task_input": true})
				r = assertFileRefusalDelivery(t, err)
				if !strings.Contains(r.Message, wantUnsupported) {
					t.Fatalf("send: got %q, want %q", r.Message, wantUnsupported)
				}
			})
		}
		if len(host.got("session.start")) != 0 || len(host.got("session.send")) != 0 {
			t.Fatalf("PID lineage mismatch reached runtime: starts=%d sends=%d", len(host.got("session.start")), len(host.got("session.send")))
		}
	})

	t.Run("named pipe FIFO refused as non-regular before os.Open", func(t *testing.T) {
		n, hub := runtimeNode(t)
		n.machineID = "box"
		assistantHub(hub)
		host, _ := dialBuiltinAgyForPromptFiles(t, n, "fifo-inst", nil)

		cwd := resolved(t, t.TempDir())
		fifoPath := filepath.Join(cwd, "pipe.fifo")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatalf("mkfifo: %v", err)
		}
		sel := fmt.Sprintf(`<persona-context kind="file" path="pipe.fifo" machine="%s" cwd="%s" launcher="agy" runtime="">Pipe</persona-context>`, n.machineID, cwd)
		wantUnavailable := i18n.T(i18n.Default, "assistant-schedule.selected_file_unavailable")

		_, err := nodeCall(t, n, "assistant.content", map[string]any{"cwd": cwd, "launcher": "agy", "text": sel})
		r := assertFileRefusalDelivery(t, err)
		if !strings.Contains(r.Message, wantUnavailable) {
			t.Fatalf("FIFO content: got %q, want %q", r.Message, wantUnavailable)
		}
		_, err = nodeCall(t, n, "assistant.send", map[string]any{"cwd": cwd, "launcher": "agy", "text": sel, "task_input": true})
		r = assertFileRefusalDelivery(t, err)
		if !strings.Contains(r.Message, wantUnavailable) {
			t.Fatalf("FIFO send: got %q, want %q", r.Message, wantUnavailable)
		}
		if len(host.got("session.start")) != 0 || len(host.got("session.send")) != 0 {
			t.Fatalf("FIFO selection reached runtime: starts=%d sends=%d", len(host.got("session.start")), len(host.got("session.send")))
		}
	})
}
