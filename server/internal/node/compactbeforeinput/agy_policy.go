package compactbeforeinput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// AgyIdlePolicy caches the manager's thresholds. Only these settings use the node's
// existing file. Account history and probe leases belong to the manager.
type AgyIdlePolicy struct {
	mu      sync.Mutex
	current atomic.Pointer[assistantwire.AgyIdleCompaction]
}

const policyFile = "agy-idle-compaction.json"

// Current shares a single cold read with callers arriving before configuration.
func (p *AgyIdlePolicy) Current(dir string) assistantwire.AgyIdleCompaction {
	if cfg := p.current.Load(); cfg != nil {
		return *cfg
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cfg := p.current.Load(); cfg != nil {
		return *cfg
	}
	cfg := assistantwire.DefaultAgyIdleCompaction()
	if dir != "" {
		raw, err := readFile(filepath.Join(dir, policyFile))
		var stored assistantwire.AgyIdleCompaction
		if err == nil && json.Unmarshal(raw, &stored) == nil {
			cfg = stored.Normalize()
		}
	}
	p.current.Store(&cfg)
	return cfg
}

// Set publishes a normalized policy immediately and serializes its atomic
// replacement on disk so a slower write cannot undo a newer configuration.
func (p *AgyIdlePolicy) Set(dir string, cfg assistantwire.AgyIdleCompaction) {
	cfg = cfg.Normalize()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current.Store(&cfg)
	if dir == "" {
		return
	}
	raw, err := json.Marshal(cfg)
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	_ = writeFile(filepath.Join(dir, policyFile), raw)
}

var (
	readFile  = os.ReadFile
	writeFile = writePolicyFile
)

func writePolicyFile(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".agy-idle-compaction-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

const (
	// Proactive idle sweeps skip dormant sessions older than this so lowering thresholds or
	// restarting the node does not wake multi-day-old finished sessions, burn tokens, and refresh
	// their updated_at timestamps into the top of the runtime's bounded recent session list.
	// When IdleMinutes is near MaxAgyIdleAutoCompactMinutes (1440m = 24h), retain a bounded
	// grace window past IdleMinutes so periodic sweeps still have time to run.
	maxIdleAge      = 24 * time.Hour
	maxIdleAgeGrace = time.Hour
)

// AgyMaxIdleAge returns the upper idle-age bound for proactive idle sweeps.
func AgyMaxIdleAge(idleMinutes int) time.Duration {
	minIdle := time.Duration(idleMinutes) * time.Minute
	return max(maxIdleAge, minIdle+maxIdleAgeGrace)
}
