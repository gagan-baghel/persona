package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"

	"github.com/google/uuid"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// benchSpoolEntries are spoolMost hook events of about 2 KB each: a full spool (about 1 MiB).
func benchSpoolEntries() []spoolEntry {
	out := make([]spoolEntry, spoolMost)
	for i := range out {
		in, _ := json.Marshal(map[string]string{"hook_event_name": "PostToolUse", "session_id": decidedSession, "tool_name": "Read",
			"cwd": "/work/project", "tool_response": strings.Repeat("x", 1900)})
		out[i] = spoolEntry{ID: uuid.NewString(), At: time.Now(), Kind: "hook", Request: nodeclient.Request{Kind: "hook", Input: in}}
	}
	return out
}

// Standby filling the spool, one hook at a time.
func BenchmarkSpoolFill(b *testing.B) {
	entries := benchSpoolEntries()
	for b.Loop() {
		b.StopTimer()
		sp := OpenSpool(filepath.Join(b.TempDir(), SpoolFile))
		b.StartTimer()
		for _, e := range entries {
			if _, err := sp.Add(e); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// Standby keeping a hook while the spool is full: the oldest entry goes.
func BenchmarkSpoolAddFull(b *testing.B) {
	entries := benchSpoolEntries()
	sp := OpenSpool(filepath.Join(b.TempDir(), SpoolFile))
	for _, e := range entries {
		if _, err := sp.Add(e); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; b.Loop(); i++ {
		e := entries[i%len(entries)]
		e.ID = uuid.NewString()
		if dropped, err := sp.Add(e); err != nil || dropped == 0 {
			b.Fatal(dropped, err)
		}
	}
}

// A connection replaying a full spool.
func BenchmarkSpoolReplay(b *testing.B) {
	entries := benchSpoolEntries()
	var file []byte
	for _, e := range entries {
		line, _ := json.Marshal(e)
		file = append(append(file, line...), '\n')
	}
	ready := make(chan struct{})
	close(ready)
	r := Replay{ownPane: func(s string) string { return s }, observe: func(nodeclient.Request, hookwire.Input, time.Time) (string, bool) { return "", true }, send: func(event) error { return nil }, logf: b.Logf}
	for b.Loop() {
		b.StopTimer()
		path := filepath.Join(b.TempDir(), SpoolFile)
		if err := os.WriteFile(path, file, 0o600); err != nil {
			b.Fatal(err)
		}
		sp := OpenSpool(path)
		r.ahead = &ReplayAhead{}
		b.StartTimer()
		r.Run(b.Context(), sp, make(chan struct{}), ready, nil)
		if left := sp.Load(); len(left) != 0 {
			b.Fatalf("%d left", len(left))
		}
	}
}
