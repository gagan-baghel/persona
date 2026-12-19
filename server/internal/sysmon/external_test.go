package sysmon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extsignal"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAttachExternalAddsNodeLocalSummary(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	host := filepath.Join(dir, "host.json")
	hostData, err := json.Marshal(map[string]any{"sample_unix": now.Unix(), "available_bytes": 2 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(host, hostData, 0o600); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(map[string]any{"version": 1, "host_memory_path": host})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "signals.json")
	if err := os.WriteFile(config, configData, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(extsignal.ConfigEnv, config)

	s := proto.MetricSample{T: now.Unix(), MemTotal: 1 << 30}
	attachExternal(&s, now)
	if s.T != now.Unix() || s.MemTotal != 1<<30 {
		t.Fatalf("base sample changed: %+v", s)
	}
	if s.External == nil || !s.External.HostPresent || s.External.HostAvailableBytes != 2<<30 {
		t.Fatalf("external summary = %+v", s.External)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				row := proto.MetricSample{}
				attachExternal(&row, now)
				if row.External == nil || !row.External.HostPresent {
					t.Errorf("concurrent node sample lost external summary")
					return
				}
			}
		}()
	}
	wg.Wait()
}
