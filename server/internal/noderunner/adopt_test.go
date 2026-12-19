//go:build !windows

package noderunner

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

// A runner in a process of its own outlives its first controller: a second one, knowing only the runner's identity and
// the sequence the first applied, adopts it and gets exactly the later output, including what came while nobody read.
func TestAdoptResumesAfterAppliedSequence(t *testing.T) {
	dir := runnerDir(t)
	m, done := runIn(t, dir, "conv-a")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	first := dial(t, m, 0)
	send(t, first, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("one\ntwo\n")})
	if e := next(t, first); e.Seq != 1 || string(e.Data) != "one" {
		t.Fatalf("first event %+v", e)
	}
	// The first controller applied seq 1 and goes away (its process ends) before it read seq 2.
	first.Close()
	located, err := Locate(ctx, dir, "conv-a", m.PID, m.StartTime)
	if err != nil || located.PID != m.PID {
		t.Fatalf("locate: %+v %v", located, err)
	}
	// Output produced while nobody controls the runner lands in its journal. The gap controller resumes from seq 1,
	// the last one this test has seen journaled: "two" may still be on its way into the journal, and a cursor past
	// the journal's last sequence is refused as a replay gap.
	gap := dial(t, m, 1)
	send(t, gap, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("three\n")})
	gap.Close()
	time.Sleep(100 * time.Millisecond) // sleep-ok: bounded wait for detached gap output to flush into the journal before Adopt
	c, adopted, err := Adopt(ctx, dir, "conv-a", m.PID, m.StartTime, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if adopted.ChildPID != m.ChildPID {
		t.Fatalf("adopted another runner: %+v", adopted)
	}
	for i, want := range []string{"two", "three"} {
		e := next(t, c)
		if e.Seq != uint64(i+2) || string(e.Data) != want {
			t.Fatalf("replay %d: %+v", i, e)
		}
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("quit\n")})
	waitExit(t, done)
}

// Adopt refuses a runner that is not the one recorded: another start time (a reused pid, a newer launch) or none.
func TestAdoptRefusesAnotherRunner(t *testing.T) {
	dir := runnerDir(t)
	m, done := runIn(t, dir, "conv-b")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, _, err := Adopt(ctx, dir, "conv-b", m.PID, m.StartTime+"x", 0); !errors.Is(err, ErrRunnerReplaced) {
		t.Fatalf("another identity adopted: %v", err)
	}
	if _, _, err := Adopt(ctx, dir, "conv-none", m.PID, m.StartTime, 0); err == nil {
		t.Fatal("a conversation without a runner adopted")
	}
	if _, _, err := Adopt(ctx, dir, "../bad", m.PID, m.StartTime, 0); err == nil {
		t.Fatal("an invalid id adopted")
	}
	c := dial(t, m, 0)
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("quit\n")})
	waitExit(t, done)
	if _, err := Locate(ctx, dir, "conv-b", m.PID, m.StartTime); err == nil {
		t.Fatal("an ended runner located")
	}
}

// The gate socket name a dead node left is freed for the next one; a live listener is never unlinked.
func TestReleaseGate(t *testing.T) {
	dir := runnerDir(t)
	ctx := context.Background()
	path, err := GatePath(dir, "conv-g")
	if err != nil || filepath.Base(path) != "conv-g.gate" {
		t.Fatal(path, err)
	}
	if err := ReleaseGate(ctx, dir, "conv-g"); err != nil {
		t.Fatalf("nothing to release: %v", err)
	}
	staleSocket(t, path)
	if err := ReleaseGate(ctx, dir, "conv-g"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale gate name kept")
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	if err := ReleaseGate(ctx, dir, "conv-g"); !errors.Is(err, ErrEndpointInUse) {
		t.Fatalf("live gate released: %v", err)
	}
}

// ReclaimAllExcept leaves the conversations a starting node adopts alone and reclaims the rest.
func TestReclaimAllExceptKeepsAdopted(t *testing.T) {
	dir := runnerDir(t)
	kept, keptDone := runIn(t, dir, "kept")
	gone, goneDone := runIn(t, dir, "gone")
	got, err := ReclaimAllExcept(context.Background(), dir, map[string]bool{"kept": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["gone"] != ReclaimStopped {
		t.Fatalf("reclaimed %v", got)
	}
	waitExit(t, goneDone)
	if (osproc.ProcIdentity{Start: gone.StartTime}).StillIs(gone.PID) {
		t.Fatal("reclaimed runner still running")
	}
	if !(osproc.ProcIdentity{Start: kept.StartTime}).StillIs(kept.PID) {
		t.Fatal("kept runner stopped")
	}
	c := dial(t, kept, 0)
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("quit\n")})
	waitExit(t, keptDone)
}

// Settle, for an adopted runner whose control stream ended, stops a CLI still running and removes the runner's names
// once it is gone.
func TestSettleAdoptedRunner(t *testing.T) {
	dir := runnerDir(t)
	m, done := runIn(t, dir, "conv-s")
	Settle(m)
	waitExit(t, done)
	assertGone(t, dir, "conv-s")
}

func legacyStartMarkForTest(t *testing.T, canonical string) string {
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

func TestReadMetadataNormalizesLegacyChildStartTime(t *testing.T) {
	dir := runnerDir(t)
	for _, tc := range []struct {
		name           string
		startTime      string
		childStartTime string
		wantStart      string
		wantChildStart string
	}{
		{
			name:           "legacy linux ticks",
			startTime:      "ticks:111",
			childStartTime: "ticks:253125168",
			wantStart:      "ticks:111",
			wantChildStart: "linux:253125168",
		},
		{
			name:           "legacy darwin usec",
			startTime:      "usec:1764780000000001",
			childStartTime: "usec:1764780000000042",
			wantStart:      "usec:1764780000000001",
			wantChildStart: "darwin:1764780000.42",
		},
		{
			name:           "legacy windows ft",
			startTime:      "ft:1700000000000000000",
			childStartTime: "ft:1700000000123456700",
			wantStart:      "ft:1700000000000000000",
			wantChildStart: "windows:133444736001234567",
		},
		{
			name:           "canonical linux unchanged",
			startTime:      "linux:111",
			childStartTime: "linux:253125168",
			wantStart:      "linux:111",
			wantChildStart: "linux:253125168",
		},
		{
			name:           "malformed child start kept non-empty so callers reject it",
			startTime:      "linux:111",
			childStartTime: "ticks:not-a-number",
			wantStart:      "linux:111",
			wantChildStart: "ticks:not-a-number",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "run", "runners", "meta.json")
			raw, err := json.Marshal(runnerproto.Metadata{
				Conv:           "meta",
				PID:            42,
				ChildPID:       43,
				StartTime:      tc.startTime,
				ChildStartTime: tc.childStartTime,
				RunnerProtocol: runnerproto.Protocol,
				Socket:         filepath.Join(dir, "run", "runners", "meta.sock"),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadMetadata(path)
			if err != nil {
				t.Fatalf("ReadMetadata: %v", err)
			}
			if got.StartTime != tc.wantStart {
				t.Fatalf("StartTime = %q, want %q", got.StartTime, tc.wantStart)
			}
			if got.ChildStartTime != tc.wantChildStart {
				t.Fatalf("ChildStartTime = %q, want %q", got.ChildStartTime, tc.wantChildStart)
			}
		})
	}
}

// During a live upgrade from a pre-upgrade runner, the still-running runner's
// in-memory StartTime uses the legacy format ("ticks:" / "usec:") and requires
// Handshake.StartTime to match it verbatim, while ReadMetadata normalizes
// ChildStartTime into procinfo's canonical StartMark format.
func TestAdoptLegacyPreUpgradeRunnerHandshake(t *testing.T) {
	selfPID := os.Getpid()
	canonicalSelf := procinfo.StartMark(selfPID)
	if canonicalSelf == "" {
		t.Skip("platform reports no process start mark")
	}
	legacySelf := legacyStartMarkForTest(t, canonicalSelf)

	dir := runnerDir(t)
	socket := filepath.Join(dir, "run", "runners", "conv-legacy.sock")
	metaPath := filepath.Join(dir, "run", "runners", "conv-legacy.json")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Emulate a live pre-upgrade runner that accepts only its stored legacy StartTime.
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var hello runnerproto.Handshake
				if err := json.NewDecoder(conn).Decode(&hello); err != nil {
					return
				}
				if hello.Conv != "conv-legacy" || hello.PID != selfPID || hello.StartTime != legacySelf || hello.Protocol != runnerproto.Protocol {
					_ = json.NewEncoder(conn).Encode(runnerproto.Event{Type: runnerproto.EventError, Message: "runner identity or protocol mismatch"})
					return
				}
				_ = json.NewEncoder(conn).Encode(runnerproto.Event{Type: runnerproto.EventReady})
				var buf [1]byte
				_, _ = conn.Read(buf[:])
			}(c)
		}
	}()

	raw, err := json.Marshal(runnerproto.Metadata{
		Conv:           "conv-legacy",
		PID:            selfPID,
		ChildPID:       selfPID,
		StartTime:      legacySelf,
		ChildStartTime: legacySelf,
		RunnerProtocol: runnerproto.Protocol,
		Socket:         socket,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Wrong or malformed start times must still be refused.
	if _, err := Locate(ctx, dir, "conv-legacy", selfPID, legacySelf+"0"); !errors.Is(err, ErrRunnerReplaced) {
		t.Fatalf("mismatched legacy start accepted: %v", err)
	}
	if _, err := Locate(ctx, dir, "conv-legacy", selfPID, "ticks:bad"); !errors.Is(err, ErrRunnerReplaced) {
		t.Fatalf("malformed start accepted: %v", err)
	}

	c, adopted, err := Adopt(ctx, dir, "conv-legacy", selfPID, legacySelf, 0)
	if err != nil {
		t.Fatalf("Adopt pre-upgrade runner: %v", err)
	}
	defer c.Close()
	if adopted.StartTime != legacySelf {
		t.Fatalf("adopted StartTime = %q, want wire value %q", adopted.StartTime, legacySelf)
	}
	if adopted.ChildStartTime != canonicalSelf {
		t.Fatalf("adopted ChildStartTime = %q, want canonical %q", adopted.ChildStartTime, canonicalSelf)
	}
}
