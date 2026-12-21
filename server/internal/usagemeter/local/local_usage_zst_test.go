package local_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/usagezst"
	"github.com/nwverse/persona/server/internal/node/usagezst/zsttest"
)

// PrepareLocalUsage must read .jsonl.zst rollouts identically to .jsonl and reject streams that hit the decompression cap.
func TestLocalUsageZstEquivalenceAndBombRejection(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Minute)
	at := now.Add(-10 * time.Minute)
	since, before := now.Add(-time.Hour), now.Add(time.Hour)
	const id = "019b6000-0000-7000-8000-000000000001"

	setupHome := func(compressed bool) (string, string) {
		home := zsttest.LocalUsageHome(t)
		workDir := zsttest.LocalUsageDir(t, home, "work-project")
		ext := ".jsonl"
		if compressed {
			ext = ".jsonl.zst"
		}
		p := filepath.Join(home, ".codex", "sessions", at.Format("2006/01/02"), "rollout-2026-01-01T00-00-00-"+id+ext)
		zsttest.WriteRollout(t, p, zsttest.SyntheticCodexRollout(id, workDir, at, "gpt-6-codex", 2, time.Minute), compressed, now)
		return home, workDir
	}

	readCount := func() int {
		recs, err := readLocalUsage(context.Background(), since, before, nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}

	setupHome(false)
	plainCount := readCount()
	home, workDir := setupHome(true)
	zstCount := readCount()
	if plainCount != 2 || zstCount != plainCount {
		t.Fatalf("PrepareLocalUsage plain=%d zst=%d, want 2", plainCount, zstCount)
	}

	// Replace with a decompression bomb exceeding the test cap: PrepareLocalUsage must reject the truncated stream.
	t.Cleanup(usagezst.SetLimitsForTest(32<<10, 2, 0))
	bombPath := filepath.Join(home, ".codex", "sessions", at.Format("2006/01/02"), "rollout-2026-01-01T00-00-00-"+id+".jsonl.zst")
	zsttest.WriteRollout(t, bombPath, zsttest.BombRollout(id, workDir, at, 256<<10), true, now.Add(time.Second))
	if got := readCount(); got != 0 {
		t.Fatalf("PrepareLocalUsage on capped bomb returned %d records, want 0", got)
	}
}
