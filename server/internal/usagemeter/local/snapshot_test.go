package local_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/usagezst/zsttest"
	"github.com/nwverse/persona/server/internal/usagemeter/local"
)

func TestLocalUsagePrivacySnapshot(t *testing.T) {
	home := zsttest.LocalUsageHome(t)
	state := filepath.Join(home, ".persona")
	now := time.Now().UTC().Truncate(time.Second)
	for _, name := range []string{"one", "two", "track"} {
		cwd := zsttest.LocalUsageDir(t, home, name)
		zsttest.WriteLocalUsageFile(t, filepath.Join(home, ".claude", "projects", "project", name+".jsonl"), fmt.Sprintf(
			`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":%q,"model":"claude-sonnet-4-6","usage":{"output_tokens":1}}}`, cwd, now.Format(time.RFC3339), name))
	}
	policy := filepath.Join(state, "agent-dirs-blocked.json")
	zsttest.WriteLocalUsageFile(t, policy, `["~/one","~/one"]`)
	link := filepath.Join(state, "selected")
	if err := os.Symlink(filepath.Join(home, "track"), link); err != nil {
		t.Fatal(err)
	}
	tracks := []string{"selected", "other"}
	key, old, err := local.PrepareLocalUsage(tracks)
	if err != nil {
		t.Fatal(err)
	}
	zsttest.WriteLocalUsageFile(t, policy, `["~/one"]`)
	if same, _, err := local.PrepareLocalUsage([]string{"other", "selected", "selected"}); err != nil || same != key {
		t.Fatalf("equivalent policy changed key: %v", err)
	}
	tracks[0] = "replaced"
	zsttest.WriteLocalUsageFile(t, policy, `["~/two"]`)
	changed, current, err := local.PrepareLocalUsage([]string{"selected", "other"})
	if err != nil || changed == key {
		t.Fatalf("blocked paths did not change key: %v", err)
	}
	if removed, _, err := local.PrepareLocalUsage(nil); err != nil || removed == changed {
		t.Fatalf("removing track did not change key: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	start, end := now.Add(-time.Hour), now.Add(time.Hour)
	if got, err := old(t.Context(), start, end); err != nil || len(got) != 1 || got[0].Session != "two" {
		t.Fatalf("original scope: %+v, %v", got, err)
	}
	if got, err := current(t.Context(), start, end); err != nil || len(got) != 1 || got[0].Session != "one" {
		t.Fatalf("changed scope: %+v, %v", got, err)
	}
	for _, invalid := range []string{".", "../outside", home} {
		if _, scan, err := local.PrepareLocalUsage([]string{invalid}); err == nil || scan != nil {
			t.Fatalf("accepted track %q", invalid)
		}
	}
	t.Setenv("PERSONA_NODE_SESSION_DIR", home)
	if _, scan, err := local.PrepareLocalUsage(nil); err == nil || scan != nil {
		t.Fatal("session-scoped process received a global scanner")
	}
}

func TestLocalUsageRolloutOrderAndAliases(t *testing.T) {
	home := zsttest.LocalUsageHome(t)
	cwd := zsttest.LocalUsageDir(t, home, "work")
	const (
		a = "019b1000-0000-7000-8000-000000000001"
		b = "019b1000-0000-7000-8000-000000000002"
		c = "019b1000-0000-7000-8000-000000000003"
	)
	now := time.Now().UTC().Truncate(time.Second)
	recent := filepath.Join(home, ".codex", "sessions", now.Format("2006/01/02"))
	archive := filepath.Join(home, ".codex", "archived_sessions")
	// Copies carry the same request key. The manager's stable time sort retains this order.
	write := func(dir, name, id string, at time.Time) string {
		path := filepath.Join(dir, "rollout-"+name+".jsonl")
		zsttest.WriteRollout(t, path, zsttest.SyntheticCodexRollout(id, cwd, now, "gpt-6-codex", 1, time.Minute), false, at)
		return path
	}
	first := write(recent, a, a, now)
	write(recent, b, b, now)
	write(recent, c, c, now.Add(time.Second))
	// This older segment is read because its thread has an active continuation.
	write(archive, a+"_"+b, a, now.Add(-2*time.Hour))
	alias := zsttest.LocalUsageDir(t, home, ".trae", "cli", "archived_sessions")
	if err := os.Symlink(first, filepath.Join(alias, "rollout-"+a+".jsonl")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		window time.Duration
		want   []string
	}{
		{time.Hour, []string{c, b, a, a}},
		{30 * 24 * time.Hour, []string{a, b, c, a}},
	} {
		records, err := readLocalUsage(t.Context(), now.Add(-tc.window), now.Add(time.Hour), nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range records {
			if r.Agent != "codex" || r.Key == "" || r.Key != records[0].Key {
				t.Fatalf("unexpected copy: %+v", r)
			}
			got = append(got, r.Session)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("window %v: got %v, want %v", tc.window, got, tc.want)
		}
	}
}

// Claude copies the same request to forks. Main transcripts across all profiles
// precede subagents and workflow agents, even when their paths sort earlier.
func TestLocalUsageClaudeProfileOrder(t *testing.T) {
	home := zsttest.LocalUsageHome(t)
	cwd := zsttest.LocalUsageDir(t, home, "work")
	now := time.Now().UTC().Truncate(time.Second)
	profile := filepath.Join(home, ".persona", "profiles", "one")
	foreign := filepath.Join(home, "other", ".persona", "profiles", "private")
	t.Setenv("CLAUDE_CONFIG_DIR", foreign)
	write := func(root, rel string, out int) {
		zsttest.WriteLocalUsageFile(t, filepath.Join(root, "projects", "p", rel), fmt.Sprintf(
			`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":"copy","model":"claude-sonnet-4-6","usage":{"output_tokens":%d}}}`, cwd, now.Format(time.RFC3339), out))
	}
	write(foreign, "private.jsonl", 99)
	write(profile, "a.jsonl", 1)
	write(filepath.Join(home, ".claude"), "b.jsonl", 2)
	write(profile, "a/subagents/agent-sub.jsonl", 3)
	write(profile, "a/subagents/workflows/run/agent-job.jsonl", 4)
	records, err := readLocalUsage(t.Context(), now.Add(-time.Hour), now.Add(time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 4 {
		t.Fatalf("expected four copies from own profiles, got %+v", records)
	}
	for i, r := range records {
		if r.Output != int64(i+1) || r.Key != records[0].Key {
			t.Fatalf("copy %d out of order: %+v", i, r)
		}
	}
}
