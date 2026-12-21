package local_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/usagezst/zsttest"
	"github.com/nwverse/persona/server/internal/tokenuse"
	"github.com/nwverse/persona/server/internal/usagemeter"
	"github.com/nwverse/persona/server/internal/usagemeter/local"
)

const (
	blockedAgentDirsFile = "agent-dirs-blocked.json"
	agyTranscriptPath    = ".system_generated/logs/transcript.jsonl"
)

func readLocalUsage(ctx context.Context, start, end time.Time, tracks []string) ([]tokenuse.Record, error) {
	_, scan, err := local.PrepareLocalUsage(tracks)
	if err != nil {
		return nil, err
	}
	return scan(ctx, start, end)
}

func TestLocalUsageAdaptersAndPrivacy(t *testing.T) {
	home := zsttest.LocalUsageHome(t)
	state := filepath.Join(home, ".persona")
	plain := zsttest.LocalUsageDir(t, home, "plain")
	protect := zsttest.LocalUsageDir(t, state, "health-m-a1", "reports")
	track := zsttest.LocalUsageDir(t, home, "external-space")
	zsttest.LocalUsageDir(t, state, "tracks")
	if err := os.Symlink(track, filepath.Join(state, "tracks", "private-space")); err != nil {
		t.Fatal(err)
	}
	blocked := zsttest.LocalUsageDir(t, home, "blocked")
	zsttest.WriteLocalUsageFile(t, filepath.Join(state, blockedAgentDirsFile), `["~/blocked"]`)
	at := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	ts := at.Format(time.RFC3339Nano)
	claudeReply := func(id, cwd string, out int) string {
		return fmt.Sprintf(`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":%q,"model":"claude-sonnet-4-6","usage":{"input_tokens":4,"output_tokens":%d,"cache_creation_input_tokens":6,"cache_read_input_tokens":90}}}`, cwd, ts, id, out)
	}
	project := filepath.Join(home, ".claude", "projects", "project")
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "normal.jsonl"), claudeReply("normal", plain, 1)+"\n"+claudeReply("normal", plain, 10))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "health.jsonl"), claudeReply("health", protect, 99))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "track.jsonl"), claudeReply("track", track, 99))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "blocked.jsonl"), claudeReply("blocked", blocked, 99))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "goes-private.jsonl"), claudeReply("public-first", plain, 99)+"\n"+claudeReply("private-second", protect, 99))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "fork.jsonl"), `{"type":"user","cwd":`+fmt.Sprintf("%q", plain)+`,"forkedFrom":{"sessionId":"unknown"}}`+"\n"+claudeReply("forked", plain, 99))
	if err := os.Symlink(filepath.Join(protect, "alias.jsonl"), filepath.Join(project, "alias.jsonl")); err != nil {
		t.Fatal(err)
	}
	zsttest.WriteLocalUsageFile(t, filepath.Join(protect, "alias.jsonl"), claudeReply("alias", plain, 99))
	zsttest.WriteLocalUsageFile(t, filepath.Join(project, "missing.jsonl"), claudeReply("unknown", "", 99))

	for i, base := range []string{filepath.Join(home, ".codex"), filepath.Join(home, ".trae", "cli")} {
		date := time.Now()
		path := filepath.Join(base, "sessions", date.Format("2006"), date.Format("01"), date.Format("02"),
			fmt.Sprintf("rollout-%s-00000000-0000-4000-8000-00000000000%d.jsonl", date.Format("2006-01-02T15-04-05"), i))
		zsttest.WriteLocalUsageFile(t, path, fmt.Sprintf(
			`{"timestamp":%q,"type":"session_meta","payload":{"cwd":%q}}`+"\n"+
				`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-5.4"}}`+"\n"+
				`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":110},"last_token_usage":{"input_tokens":100,"cached_input_tokens":90,"cache_write_input_tokens":6,"output_tokens":10}}}}`,
			ts, plain, ts, at.Add(time.Duration(i)*time.Millisecond).Format(time.RFC3339Nano)))
	}
	for _, engine := range []string{"pi", "omp"} {
		zsttest.WriteLocalUsageFile(t, filepath.Join(home, "."+engine, "agent", "sessions", "project", "time_"+engine+".jsonl"),
			fmt.Sprintf(`{"type":"session","cwd":%q}`+"\n"+
				`{"type":"message","id":%q,"timestamp":%q,"message":{"role":"assistant","model":"gpt-5.4","usage":{"input":4,"cacheRead":90,"cacheWrite":6,"output":10}}}`, plain, engine, ts))
	}
	for _, entry := range []struct{ id, cwd string }{{"normal", plain}, {"protected", protect}, {"unknown", ""}} {
		conv := filepath.Join(home, ".gemini", "antigravity-cli", "brain", entry.id)
		if entry.cwd != "" {
			zsttest.WriteLocalUsageFile(t, filepath.Join(conv, ".persona-session.json"), fmt.Sprintf("{\n  \"cwd\": %q\n}", entry.cwd))
		}
		zsttest.WriteLocalUsageFile(t, filepath.Join(conv, agyTranscriptPath), fmt.Sprintf(
			`{"type":"PLANNER_RESPONSE","status":"FINISHED","created_at":%q,"model":"gemini-2.5-pro","usage":{"input_tokens":4,"cache_read_tokens":90,"cache_write_tokens":6,"output_tokens":10}}`, ts))
	}

	records, err := readLocalUsage(t.Context(), at.Add(-time.Hour), at.Add(time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range records {
		if seen[r.Agent] || r.Input != 4 || r.Output != 10 || r.CacheRead != 90 || r.CacheWrite != 6 {
			t.Fatalf("unexpected %s usage: %+v", r.Agent, r.Tokens)
		}
		seen[r.Agent] = true
	}
	for _, agent := range usagemeter.FileAgents() {
		if agent != tokenuse.Opencode && !seen[agent] {
			t.Errorf("%s did not produce a step", agent)
		}
	}
}

func TestLocalUsageScopeFailsClosed(t *testing.T) {
	home := zsttest.LocalUsageHome(t)
	state := filepath.Join(home, ".persona")
	zsttest.LocalUsageDir(t, state, "health")
	zsttest.WriteLocalUsageFile(t, filepath.Join(state, blockedAgentDirsFile), "invalid")
	if got, err := readLocalUsage(t.Context(), time.Now().Add(-time.Hour), time.Now(), nil); err == nil || len(got) > 0 {
		t.Fatal("unreadable privacy policy must withhold all usage")
	}
}

func TestLocalUsageOpencodePrivacy(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3:", err)
	}
	home := zsttest.LocalUsageHome(t)
	state := filepath.Join(home, ".persona")
	plain := zsttest.LocalUsageDir(t, home, "plain")
	health := zsttest.LocalUsageDir(t, state, "health-m-a1", "reports")
	track := zsttest.LocalUsageDir(t, state, "project")
	blocked := zsttest.LocalUsageDir(t, home, "blocked")
	zsttest.WriteLocalUsageFile(t, filepath.Join(state, blockedAgentDirsFile), `["~/blocked"]`)
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(health, alias); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(home, "opencode.db")
	t.Setenv("PERSONA_OPENCODE_DB", db)
	start := time.Unix(1_700_000_000, 0)
	end := start.Add(time.Hour)
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	step := func(id, session string, at time.Time, data string) string {
		return fmt.Sprintf(`INSERT INTO session_message VALUES (%s, %s, 'assistant', %d, %s)`,
			quote(id), quote(session), at.UnixMilli(), quote(data))
	}
	const metered = `{"time":{"completed":1},"model":{"id":"gpt-5.4"},"tokens":{"input":4,"output":10,"cache":{"read":90,"write":6}}}`
	sql := []string{
		`CREATE TABLE session (id TEXT PRIMARY KEY, directory TEXT)`,
		`CREATE TABLE session_message (id TEXT PRIMARY KEY, session_id TEXT, type TEXT, time_created INTEGER, data TEXT)`,
		step("older", "ses_1", start.Add(-time.Hour), metered),
		step("prior", "ses_1", start.Add(-2*time.Second), metered),
		step("unfinished", "ses_1", start.Add(-time.Second), `{"tokens":{"input":4}}`),
		step("zero", "ses_1", start.Add(-time.Millisecond), `{"time":{"completed":1}}`),
		step("first", "ses_1", start, metered),
		step("second", "ses_1", start, metered),
		step("at-end", "ses_1", end, metered),
	}
	for _, s := range []struct{ id, cwd string }{
		{"ses_1", plain}, {"health", health}, {"track", track}, {"blocked", blocked}, {"alias", alias},
		{"unknown", ""}, {"invalid'id", plain},
	} {
		sql = append(sql, fmt.Sprintf(`INSERT INTO session VALUES (%s, %s)`, quote(s.id), quote(s.cwd)))
		if s.id != "ses_1" {
			// Private rows must be excluded before SQLite extracts their usage columns.
			sql = append(sql, step(s.id, s.id, start, "invalid usage JSON"))
		}
	}
	if out, err := exec.Command(sqlite, "-bail", db, strings.Join(sql, ";\n")).CombinedOutput(); err != nil {
		t.Fatalf("create SQLite fixture: %v: %s", err, out)
	}
	read := func(t *testing.T) []tokenuse.Record {
		t.Helper()
		records, err := readLocalUsage(t.Context(), start, end, []string{"project"})
		if err != nil {
			t.Fatal(err)
		}
		return records
	}
	records := read(t)
	if len(records) != 3 {
		t.Fatalf("got %d steps, want one predecessor and two in the window", len(records))
	}
	for i, id := range []string{"prior", "first", "second"} {
		r := records[i]
		if r.Agent != tokenuse.Opencode || r.Key != "opencode:"+id || r.Input != 4 || r.Output != 10 || r.CacheRead != 90 || r.CacheWrite != 6 {
			t.Fatalf("step %d = %+v", i, r)
		}
	}
	if _, err := os.Stat(db + "-journal"); !os.IsNotExist(err) {
		t.Fatalf("read created a journal: %v", err)
	}
	t.Run("companion symlink", func(t *testing.T) {
		private := filepath.Join(health, "private-wal")
		zsttest.WriteLocalUsageFile(t, private, "private companion")
		wal := db + "-wal"
		if err := os.Symlink(private, wal); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(wal); err != nil {
				t.Error(err)
			}
		})
		if got := read(t); len(got) != 0 {
			t.Fatalf("linked companion returned %d steps", len(got))
		}
	})
	t.Run("database symlink into Health", func(t *testing.T) {
		if err := os.Rename(db, filepath.Join(health, "private.db")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(health, "private.db"), db); err != nil {
			t.Fatal(err)
		}
		if got := read(t); len(got) != 0 {
			t.Fatalf("linked database returned %d steps", len(got))
		}
	})
}
