//go:build !windows

package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/procinfo"
)

func legacyStartMarkForMCPTest(t *testing.T, canonical string) string {
	t.Helper()
	switch {
	case strings.HasPrefix(canonical, "linux:"):
		return "ticks:" + strings.TrimPrefix(canonical, "linux:")
	case strings.HasPrefix(canonical, "darwin:"):
		secStr, usecStr, ok := strings.Cut(strings.TrimPrefix(canonical, "darwin:"), ".")
		if !ok {
			t.Fatalf("unexpected darwin mark %q", canonical)
		}
		sec, err1 := strconv.ParseInt(secStr, 10, 64)
		usec, err2 := strconv.ParseInt(usecStr, 10, 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("parse darwin mark %q: %v %v", canonical, err1, err2)
		}
		return "usec:" + strconv.FormatInt(sec*1_000_000+usec, 10)
	default:
		t.Skipf("no legacy start mark mapping for %q on %s", canonical, runtime.GOOS)
		return ""
	}
}

func rewriteRunnerChildStartTime(t *testing.T, dir, conv, childStart string) {
	t.Helper()
	path := filepath.Join(dir, "run", "runners", conv+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m runnerproto.Metadata
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m.ChildStartTime = childStart
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// An adopted runner-hosted Claude conversation must preserve the same canonical
// procinfo.StartMark pidStart as a freshly spawned process so localAssistantRoots
// and mcpAssistantOf recognize its MCP subprocess as the assistant rather than
// downgrading it to an agent caller.
func TestAdoptedRunnerPreservesMCPAssistantIdentity(t *testing.T) {
	if procStartMark(os.Getpid()) == "" {
		t.Skip("platform reports no process start mark")
	}
	resetRunnerHandover(t)
	dir, err := os.MkdirTemp("", "nho-mcp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	a := residentFixture(t, dir, "v1")
	writeScript(t, filepath.Join(os.Getenv("HOME"), "bin", "claude"), "#!/bin/sh\n"+fakeCLI, 0o700)
	id := newUUID()
	p, err := a.n.spawnClaude(id, t.TempDir(), "claude", false, false, cliExec())
	if err != nil {
		t.Fatal(err)
	}
	if p.runner == nil {
		t.Fatal("not runner-hosted")
	}
	a.n.mu.Lock()
	a.n.processes.Register(id, "", p)
	a.n.mu.Unlock()
	if err := p.control(ctx, map[string]any{"subtype": "set_permission_mode", "mode": "default"}); err != nil {
		t.Fatal(err)
	}

	meta := p.runner.meta
	wantStart := procinfo.StartMark(meta.ChildPID)
	if wantStart == "" {
		t.Fatalf("procinfo.StartMark(%d) is empty for live child", meta.ChildPID)
	}
	if meta.ChildStartTime != wantStart {
		t.Fatalf("runner metadata ChildStartTime = %q, want canonical procinfo.StartMark %q", meta.ChildStartTime, wantStart)
	}
	if roots := a.n.localAssistantRoots(); roots[meta.ChildPID] != id {
		t.Fatalf("pre-handover localAssistantRoots = %v, want pid %d -> %s", roots, meta.ChildPID, id)
	}

	exitHot(t, a, "")

	// Adopt in a fresh resident node B and chain directly into MCP root verification.
	b := residentFixture(t, dir, "v2")
	adoptOrReclaimRunnersIn(ctx, dir, "v2", func(string, ...any) {})
	b.n.installRunnerAdoptions()
	adopted := b.n.keeper().adopt(b.n)
	if len(adopted) != 1 || adopted[0].id != id {
		t.Fatalf("adopted = %v, want [%s]", adopted, id)
	}
	q := adopted[0]
	if q.cmd == nil || q.cmd.Process == nil || q.cmd.Process.Pid != meta.ChildPID {
		t.Fatalf("adopted process = %+v, want pid %d", q.cmd, meta.ChildPID)
	}
	if q.pidStart != wantStart {
		t.Fatalf("adopted pidStart = %q, want %q", q.pidStart, wantStart)
	}
	if roots := b.n.localAssistantRoots(); roots[meta.ChildPID] != id {
		t.Fatalf("post-handover localAssistantRoots = %v, want pid %d -> %s", roots, meta.ChildPID, id)
	}
	const mcpChildPID = 999991
	parent := func(pid int) (int, error) {
		if pid == mcpChildPID {
			return meta.ChildPID, nil
		}
		return parentPID(pid)
	}
	if gotID, rt, ok := b.n.mcpAssistantOf(mcpChildPID, nil, parent, id); !ok || gotID != id || rt != nil {
		t.Fatalf("mcpAssistantOf(adopted) = (%q, %v, %v), want (%q, nil, true)", gotID, rt, ok, id)
	}
	// Spoofed session_id from a descendant of the adopted assistant stays bound to the OS-verified conversation.
	if gotID, rt, ok := b.n.mcpAssistantOf(mcpChildPID, nil, parent, "spoofed-session"); !ok || gotID != id || rt != nil {
		t.Fatalf("mcpAssistantOf(spoofed) = (%q, %v, %v), want (%q, nil, true)", gotID, rt, ok, id)
	}

	// PID reuse must still be rejected after adoption.
	t.Run("pid_reuse_rejected", func(t *testing.T) {
		reused := "linux:1"
		if wantStart == reused {
			reused = "linux:2"
		}
		stubStartMarks(t, map[int]string{meta.ChildPID: reused})
		if roots := b.n.localAssistantRoots(); roots[meta.ChildPID] != "" {
			t.Fatalf("reused pid stayed in localAssistantRoots: %v", roots)
		}
		if gotID, _, ok := b.n.mcpAssistantOf(mcpChildPID, nil, parent, id); ok {
			t.Fatalf("reused pid descendant attributed to %q", gotID)
		}
	})

	q.stop()
	select {
	case <-q.exited:
	case <-ctx.Done():
		t.Fatal("adopted conversation did not stop")
	}
	waitWithin(t, 15*time.Second, "runner gone", func() bool {
		_, err := os.Stat(runnerRecordPath(dir, id))
		return errors.Is(err, os.ErrNotExist) && !(osproc.ProcIdentity{Start: meta.StartTime}).StillIs(meta.PID)
	})
}

// Upgrading over a live runner whose on-disk metadata carries a legacy
// "ticks:" / "usec:" child_start_time normalizes it strictly at ReadMetadata so
// MCP verification succeeds, while wrong, malformed, or missing child_start_time
// values are strictly rejected.
func TestAdoptedRunnerLegacyAndInvalidChildStartTime(t *testing.T) {
	if procStartMark(os.Getpid()) == "" {
		t.Skip("platform reports no process start mark")
	}
	resetRunnerHandover(t)
	dir, err := os.MkdirTemp("/tmp", "nho-leg-") // its runners' unix socket paths stay short (macOS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	a := residentFixture(t, dir, "v1")
	writeScript(t, filepath.Join(os.Getenv("HOME"), "bin", "claude"), "#!/bin/sh\n"+fakeCLI, 0o700)
	id := newUUID()
	p, err := a.n.spawnClaude(id, t.TempDir(), "claude", false, false, cliExec())
	if err != nil {
		t.Fatal(err)
	}
	a.n.mu.Lock()
	a.n.processes.Register(id, "", p)
	a.n.mu.Unlock()
	if err := p.control(ctx, map[string]any{"subtype": "set_permission_mode", "mode": "default"}); err != nil {
		t.Fatal(err)
	}
	meta := p.runner.meta
	wantStart := procinfo.StartMark(meta.ChildPID)
	legacyChildStart := legacyStartMarkForMCPTest(t, wantStart)
	wrongLegacyStart := legacyChildStart + "0"

	exitHot(t, a, "")
	recBytes, err := os.ReadFile(runnerRecordPath(dir, id))
	if err != nil {
		t.Fatal(err)
	}

	const mcpChildPID = 999992
	parent := func(pid int) (int, error) {
		if pid == mcpChildPID {
			return meta.ChildPID, nil
		}
		return parentPID(pid)
	}

	var lastQ *assistantProc
	for _, tc := range []struct {
		name           string
		childStartTime string
		wantVerified   bool
		wantPIDStart   string
	}{
		{
			name:           "legacy_matching_child_start_normalized",
			childStartTime: legacyChildStart,
			wantVerified:   true,
			wantPIDStart:   wantStart,
		},
		{
			name:           "wrong_legacy_child_start_rejected",
			childStartTime: wrongLegacyStart,
			wantVerified:   false,
		},
		{
			name:           "malformed_child_start_rejected",
			childStartTime: "ticks:not-a-number",
			wantVerified:   false,
			wantPIDStart:   "ticks:not-a-number",
		},
		{
			name:           "non_canonical_leading_zero_rejected",
			childStartTime: "linux:01",
			wantVerified:   false,
			wantPIDStart:   "linux:01",
		},
		{
			name:           "missing_child_start_rejected",
			childStartTime: "",
			wantVerified:   false,
			wantPIDStart:   "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(runnerRecordPath(dir, id), recBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			rewriteRunnerChildStartTime(t, dir, id, tc.childStartTime)

			bf := residentFixture(t, dir, "v2")
			adoptOrReclaimRunnersIn(ctx, dir, "v2", func(string, ...any) {})
			bf.n.installRunnerAdoptions()
			adopted := bf.n.keeper().adopt(bf.n)
			if len(adopted) != 1 || adopted[0].id != id {
				t.Fatalf("adopted = %v, want [%s]", adopted, id)
			}
			q := adopted[0]
			lastQ = q
			if tc.wantPIDStart != "" && q.pidStart != tc.wantPIDStart {
				t.Fatalf("pidStart = %q, want %q", q.pidStart, tc.wantPIDStart)
			}
			if tc.childStartTime == "" && q.cmd != nil && q.cmd.Process != nil {
				t.Fatalf("unmarked adopted process unexpectedly kept cmd.Process: %+v", q.cmd.Process)
			}

			roots := bf.n.localAssistantRoots()
			gotID, _, ok := bf.n.mcpAssistantOf(mcpChildPID, nil, parent, id)
			if tc.wantVerified {
				if roots[meta.ChildPID] != id {
					t.Fatalf("localAssistantRoots = %v, want pid %d -> %s", roots, meta.ChildPID, id)
				}
				if !ok || gotID != id {
					t.Fatalf("mcpAssistantOf = (%q, %v), want (%q, true)", gotID, ok, id)
				}
			} else {
				if roots[meta.ChildPID] != "" {
					t.Fatalf("invalid/mismatched child start admitted to localAssistantRoots: %v", roots)
				}
				if ok {
					t.Fatalf("invalid/mismatched child start verified as assistant %q", gotID)
				}
			}

			killNodeOf(bf, q)
			lastQ = nil
		})
	}

	// Re-adopt once with valid metadata to tear down the real runner cleanly.
	if lastQ == nil {
		if err := os.WriteFile(runnerRecordPath(dir, id), recBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rewriteRunnerChildStartTime(t, dir, id, wantStart)
		cf := residentFixture(t, dir, "v2")
		adoptOrReclaimRunnersIn(ctx, dir, "v2", func(string, ...any) {})
		cf.n.installRunnerAdoptions()
		adopted := cf.n.keeper().adopt(cf.n)
		if len(adopted) != 1 {
			t.Fatalf("cleanup adoption failed: %v", adopted)
		}
		lastQ = adopted[0]
	}
	lastQ.stop()
	select {
	case <-lastQ.exited:
	case <-ctx.Done():
		t.Fatal("cleanup runner did not stop")
	}
	waitWithin(t, 15*time.Second, "runner gone", func() bool {
		_, err := os.Stat(runnerRecordPath(dir, id))
		return errors.Is(err, os.ErrNotExist) && !(osproc.ProcIdentity{Start: meta.StartTime}).StillIs(meta.PID)
	})
}
