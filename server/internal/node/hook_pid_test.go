package node

import (
	"os"
	"testing"
	"time"
)

func TestHookBypassRequiresMatchingStart(t *testing.T) {
	pid := os.Getpid()
	start := procStartMark(pid)
	if start == "" {
		t.Skip("process start marks unavailable")
	}
	old := processArgv
	reads := 0
	processArgv = func(got int) ([]string, error) {
		if got != pid {
			t.Fatalf("read argv of PID %d, want %d", got, pid)
		}
		reads++
		return []string{"claude", "--dangerously-skip-permissions"}, nil
	}
	t.Cleanup(func() { processArgv = old })
	for _, tc := range []struct {
		name, start string
		want        bool
	}{
		{"matching", start, true},
		{"reused PID", start + "1", false},
		{"missing start", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads = 0
			h := newHookTurns()
			h.Agent("session", pid, tc.start, time.Now())
			h.Agent("session", pid, tc.start, time.Now())
			if got := h.CanBypass("session"); got != tc.want {
				t.Fatalf("canBypass = %v, want %v", got, tc.want)
			}
			wantReads := 0
			if tc.want {
				wantReads = 1
			}
			if reads != wantReads {
				t.Fatalf("argv reads = %d, want %d", reads, wantReads)
			}
		})
	}
	h := newHookTurns()
	h.Agent("session", pid, start, time.Now())
	h.Agent("session", pid, start+"1", time.Now())
	if h.CanBypass("session") {
		t.Fatal("reused PID retained cached bypass")
	}
}
