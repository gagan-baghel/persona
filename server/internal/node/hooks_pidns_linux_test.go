//go:build linux

package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func TestHookConnVerifiesPIDNamespace(t *testing.T) {
	for _, tc := range []struct {
		name string
		peer int
		err  error
	}{
		{"same namespace", os.Getpid(), nil},
		{"sibling namespace", 0, nil},
		{"unreadable peer", 0, errors.New("peer credentials unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _, _ := herdrNode(t)
			// New wires a hookTurns store; the shared test Node leaves it nil, which is safe for callers but drops
			// every recorded identity. Install the same store construction uses so the translated identity is stored.
			n.hooks = newHookTurns()
			oldPeer, oldArgv := hookPeerPID, processArgv
			hookPeerPID = func(net.Conn) (int, error) { return tc.peer, tc.err }
			reads := 0
			processArgv = func(int) ([]string, error) {
				reads++
				return []string{"claude", "--dangerously-skip-permissions"}, nil
			}
			t.Cleanup(func() { hookPeerPID, processArgv = oldPeer, oldArgv })
			server, client := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			done := make(chan struct{})
			go func() { defer close(done); n.serveHookConn(context.Background(), server, nil) }()
			req := hookReq("SessionStart", "", func(r *sockRequest) {
				r.AgentPID, r.AgentStart = os.Getpid(), procStartMark(os.Getpid())
			})
			if err := json.NewEncoder(client).Encode(req); err != nil {
				t.Fatal(err)
			}
			var reply any
			if err := json.NewDecoder(client).Decode(&reply); err != nil {
				t.Fatal(err)
			}
			<-done
			wantStart, wantReads := "", 0
			if tc.peer > 0 {
				wantStart, wantReads = req.AgentStart, 1
			}
			if pid, start := n.hooks.Process(reportSession); pid != tc.peer || start != wantStart {
				t.Fatalf("stored identity (%d, %q), want (%d, %q)", pid, start, tc.peer, wantStart)
			}
			if reads != wantReads {
				t.Fatalf("host argv reads = %d, want %d", reads, wantReads)
			}
		})
	}
}

func TestTranslatedHookPIDChecksReportedStart(t *testing.T) {
	pid := os.Getpid()
	start := procStartMark(pid)
	const inner = 42
	oldSelf, oldNS, oldPIDs, oldRunning := readSelfPIDNS, readProcPIDNS, readProcNSpids, runningPIDs
	readSelfPIDNS = func() string { return "host" }
	readProcPIDNS = func(int) string { return "child" }
	readProcNSpids = func(int) []int { return []int{pid, inner} }
	runningPIDs = func() map[int]bool { return map[int]bool{pid: true} }
	resetNSPIDCache()
	t.Cleanup(func() {
		readSelfPIDNS, readProcPIDNS, readProcNSpids, runningPIDs = oldSelf, oldNS, oldPIDs, oldRunning
		resetNSPIDCache()
	})
	oldArgv := processArgv
	reads := 0
	processArgv = func(int) ([]string, error) { reads++; return []string{"claude", "--dangerously-skip-permissions"}, nil }
	t.Cleanup(func() { processArgv = oldArgv })
	for _, reported := range []string{start, start + "1", ""} {
		reads = 0
		hostPID, gotStart := translatePeerPID(pid, inner, reported)
		if hostPID != pid || gotStart != reported {
			t.Fatalf("translated identity = (%d, %q), want (%d, %q)", hostPID, gotStart, pid, reported)
		}
		h := newHookTurns()
		h.Agent("session", hostPID, gotStart, time.Now())
		want := reported == start
		if h.CanBypass("session") != want || (reads == 1) != want {
			t.Fatalf("reported start %q: bypass=%v, argv reads=%d", reported, h.CanBypass("session"), reads)
		}
	}
}
