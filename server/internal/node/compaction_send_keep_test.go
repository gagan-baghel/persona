package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// #21579: a restart during compaction would orphan its running status.
func TestAssistantSendKeepsCompactingProcessForRestart(t *testing.T) {
	f, cwd := cliTestBash(t), t.TempDir()
	id, err := f.n.assistantSend(context.Background(), "", cwd, "claude", "first hello", nil, "", "", cliExec())
	if err != nil {
		t.Fatal(err)
	}
	f.idle(t, id)

	// Let the first turn's result settle, then make later user lines not answer immediately so the simulated
	// compaction stays in flight for the assertions.
	if err := os.WriteFile(filepath.Join(f.dir, "hold"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	p := f.proc(id)
	if p == nil {
		t.Fatal("no process for the conversation")
	}

	// Simulate an in-place main-chat compaction on the live process and its session record.
	startedAt := time.Now().UTC().Add(-time.Second)
	p.mu.Lock()
	p.compacting, p.manual = true, true
	p.lastActive = time.Now()
	p.mu.Unlock()
	f.n.setCompaction(id, "", &proto.Compaction{State: proto.CompactionRunning, StartedAt: startedAt})

	// The instructions file the process started without now exists with content: instructionsStale() would force a
	// fresh process on the next send in the ordinary idle path.
	if err := os.WriteFile(filepath.Join(cwd, "CLAUDE.md"), []byte("# Persona instructions\nnew prompts after upgrade\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := f.n.assistantSend(context.Background(), id, "", "", "owner message while compacting", nil, "", "", cliExec()); err != nil {
		t.Fatalf("send during compaction: %v", err)
	}

	if f.proc(id) != p || !p.alive() {
		t.Fatal("compacting process was stopped or replaced")
	}

	// The owner message was delivered to the retained process's stdin.
	cliWait(t, "owner message written to the compacting process", func() bool {
		return strings.Contains(f.file("stdin.jsonl"), "owner message while compacting")
	})

	// Exactly one spawn argv record: the stale-instructions restart path did not start a replacement process.
	if argv := f.file("cli-argv"); strings.Count(argv, "--session-id") != 1 {
		t.Fatalf("expected exactly one claude spawn, argv records:\n%s", argv)
	}

	// The compaction record is still running and the retained process still owns it; the sweep must not orphan it.
	if c := f.session(t, id).Compaction; c == nil || c.State != proto.CompactionRunning {
		t.Fatalf("compaction record after send = %+v, want running", c)
	}
	f.n.sweepCompactions()
	if c := f.session(t, id).Compaction; c == nil || c.State != proto.CompactionRunning {
		t.Fatalf("sweep ended the compaction the live process still owns: %+v", c)
	}
}

func TestMCPSchemaStaleResumesOnlyWhenIdle(t *testing.T) {
	f, cwd := cliTestBash(t), t.TempDir()
	send := func(id string) string {
		t.Helper()
		id, err := f.n.assistantSend(t.Context(), id, cwd, "claude", "hello", nil, "", "", cliExec())
		if err != nil {
			t.Fatal(err)
		}
		f.idle(t, id)
		return id
	}
	f.fh.setCatalog("first", nil)
	id := send("")
	p := f.proc(id)
	writeFakeClaudeTranscript(t, f.n, id)
	send(id)
	checkKept := func() {
		t.Helper()
		if f.proc(id) != p || !p.alive() || p.startupCatalog() != "first" {
			t.Fatal("active process replaced or marked current")
		}
	}
	checkKept()
	manual := func(on bool) { p.mu.Lock(); p.manual = on; p.mu.Unlock() }
	f.fh.setCatalog("second", nil)
	manual(true)
	send(id)
	checkKept()
	manual(false)
	// Work begins during the RPC, after the initial idle check.
	f.fh.setCatalog("second", func() { manual(true) })
	send(id)
	checkKept()
	manual(false)
	// A live hook is only visible to stopSettled's final check.
	leave := make(chan func(), 1)
	f.fh.setCatalog("second", func() { leave <- f.n.hookFlights.enter(id) })
	send(id)
	checkKept()
	select {
	case release := <-leave:
		release()
	default:
		t.Fatal("no probe during hook race")
	}
	send(id)
	resumed := f.proc(id)
	if resumed == p || resumed.startupCatalog() != "second" {
		t.Fatal("idle process did not refresh")
	}
	send(id)
	if f.proc(id) != resumed || strings.Count(f.file("cli-argv"), "--resume "+id) != 1 {
		t.Fatal("expected exactly one resume")
	}
}

func TestWarmSpareRejectsStaleCatalog(t *testing.T) {
	f, cwd := cliTestBash(t), t.TempDir()
	f.fh.setCatalog("before", nil)
	if err := f.n.assistantWarm(cwd, "claude", cliExec()); err != nil {
		t.Fatal(err)
	}
	f.n.mu.Lock()
	spare := f.n.spare
	f.n.mu.Unlock()
	if spare == nil || spare.startupCatalog() != "before" {
		t.Fatal("missing warm snapshot")
	}
	f.fh.setCatalog("after", nil)
	id, err := f.n.assistantSend(t.Context(), "", cwd, "claude", "hello", nil, "", "", cliExec())
	if err != nil {
		t.Fatal(err)
	}
	f.idle(t, id)
	if id == spare.id || f.proc(id).startupCatalog() != "after" || spare.startupCatalog() != "before" {
		t.Fatal("stale spare was adopted or relabeled")
	}
}
