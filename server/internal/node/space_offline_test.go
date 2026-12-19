package node

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/identity"
)

// A quiet Space conversation used to share the general 80-row budget and the seven-day cutoff with ordinary coding
// transcripts. It now has its own bucket and a 30-day window, while an explicit keep still wins at any age.
func TestSpaceOfflineBucketOutlastsOtherWorkspacesAndSevenDays(t *testing.T) {
	n, _ := claudeHome(t)
	n.metas, n.bgScans = map[string]quickMeta{}, map[string]*bgScan{}
	spaceDir := filepath.Join(n.home, "named-space")
	if err := os.MkdirAll(spaceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	identity.SetTrackDirs("node-space-offline-test", map[string]string{spaceDir: "qa-space"})
	t.Cleanup(func() { identity.SetTrackDirs("node-space-offline-test", nil) })

	dir := filepath.Join(n.home, ".claude", "projects", projectName("/src/app"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(targetDir, id, cwd string, age time.Duration) {
		t.Helper()
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(targetDir, id+".jsonl")
		body := fmt.Sprintf(`{"type":"user","uuid":"u1","timestamp":"2026-10-20T10:00:00Z","cwd":%q,"message":{"role":"user","content":"hi"}}`+"\n"+
			`{"type":"assistant","uuid":"a1","timestamp":"2026-10-20T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}`+"\n", cwd)
		if err := os.WriteFile(p, []byte(body+strings.Repeat(" ", 4096)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}

	const spaceID = "dddddddd-0000-0000-0000-000000000011"
	const staleID = "dddddddd-0000-0000-0000-000000000012"
	const keptID = "dddddddd-0000-0000-0000-000000000013"
	const healthID = "dddddddd-0000-0000-0000-000000000014"
	healthProject := filepath.Join(n.home, ".claude", "projects", projectName(identity.HealthDir(n.home)))
	spaceProject := filepath.Join(n.home, ".claude", "projects", projectName(spaceDir))
	write(spaceProject, spaceID, spaceDir, 10*24*time.Hour) // past the ordinary seven days, inside the Space window
	write(spaceProject, staleID, spaceDir, 31*24*time.Hour) // past even the Space window
	write(spaceProject, keptID, spaceDir, 40*24*time.Hour)  // old, but explicitly kept
	write(healthProject, healthID, identity.HealthDir(n.home), 10*24*time.Hour)
	legacyHealthID := "dddddddd-0000-0000-0000-000000000015"
	legacyHealth := filepath.Join(n.home, compat.StateDir, "health")
	legacyProject := filepath.Join(n.home, ".claude", "projects", projectName(legacyHealth))
	write(legacyProject, legacyHealthID, legacyHealth, 10*24*time.Hour)
	for i := 0; i < 85; i++ {
		write(dir, fmt.Sprintf("eeeeeeee-0000-0000-0000-%012d", i), "/src/app", time.Duration(i+1)*time.Minute)
	}

	listed := func() map[string]bool {
		out := map[string]bool{}
		for _, c := range n.scanOffline() {
			out[c.SessionID] = true
		}
		return out
	}
	got := listed()
	if !got[spaceID] || !got[healthID] || !got[legacyHealthID] {
		t.Fatalf("10-day-old Space/Health conversations are not listed: %v", got)
	}
	if got[staleID] {
		t.Fatal("31-day-old unkept Space conversation should stay outside the Space window")
	}
	if got[keptID] {
		t.Fatal("the old kept conversation is not listed before setKept (test premise)")
	}
	ordinary := 0
	for id := range got {
		if strings.HasPrefix(id, "eeeeeeee") {
			ordinary++
		}
	}
	if ordinary > 80 {
		t.Fatalf("ordinary bucket listed %d, want at most 80", ordinary)
	}

	n.setKept([]string{keptID})
	if got := listed(); !got[keptID] {
		t.Fatal("keep must bypass the Space age window")
	}
}
