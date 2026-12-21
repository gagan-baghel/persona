package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/proto"
)

// The node may be replacing the status file just as `persona-link status` reads it, and another handle has the file
// for that moment: the read is tried again.
func TestStatusReadsAPluginStatusBeingReplaced(t *testing.T) {
	f, _ := pluginEnv(t)
	b, _ := json.Marshal(proto.ClaudePlugin{State: proto.ClaudePluginInstalled, Version: "0.1.0"})
	if err := os.MkdirAll(f.personaDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.personaDir(), claudePluginStatusFile)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	waits := 0
	f.env.sleep = func(time.Duration) {
		waits++
		if waits == 1 {
			windows.CloseHandle(h)
		}
	}
	st := f.env.savedPluginStatus()
	if st == nil || st.Version != "0.1.0" {
		t.Fatalf("status %+v, want the saved one", st)
	}
	if waits == 0 {
		t.Fatal("the read never met the other handle")
	}
}
