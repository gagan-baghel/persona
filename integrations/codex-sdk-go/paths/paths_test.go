package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRolloutIDMatchesCanonicalVectors(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/h/.codex/sessions/2026/01/02/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{"/h/.codex/archived_sessions/rollout-2026-01-02T03-04-05-0199A1B2-C3D4-7E5F-8A9B-0C1D2E3F4A5B.jsonl", "0199A1B2-C3D4-7E5F-8A9B-0C1D2E3F4A5B"},
		{"/h/.codex/archived_sessions/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl.zst", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{`C:\Users\u\.codex\sessions\2026\01\02\rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl`, "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{"0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{"rollout-time-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b_11111111-2222-3333-4444-555555555555.jsonl", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{"rollout-time-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b_11111111-2222-3333-4444-555555555555_aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.jsonl", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"},
		{"/h/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl.tmp", ""},
		{"/h/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5.jsonl", ""},
		{"/h/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5g.jsonl", ""},
		{"/h/rollout-2026-01-02T03-04-05-0199a1b2_c3d4-7e5f-8a9b-0c1d2e3f4a5b.jsonl", ""},
		{"/h/rollout-2026-01-02T03-04-05-0199a1b2-c3d4-7e5f-8a9b0-c1d2e3f4a5b.jsonl", ""},
		{"/h/rollout-2026-01-02T03-04-05-plain.jsonl", ""},
		{".jsonl", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := RolloutID(tc.path); got != tc.want {
			t.Errorf("RolloutID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestIsUUID(t *testing.T) {
	if !IsUUID("0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b") {
		t.Error("lowercase uuid should pass")
	}
	if !IsUUID("0199A1B2-C3D4-7E5F-8A9B-0C1D2E3F4A5B") {
		t.Error("uppercase uuid should pass")
	}
	for _, bad := range []string{"", "short", "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5", "0199a1b2_c3d4-7e5f-8a9b-0c1d2e3f4a5b"} {
		if IsUUID(bad) {
			t.Errorf("IsUUID(%q) should be false", bad)
		}
	}
}

func TestBrandHomeEnvOverride(t *testing.T) {
	t.Setenv("CODEX_HOME", "/custom/codex")
	if got := Codex.Home(); got != "/custom/codex" {
		t.Fatalf("Codex.Home = %q", got)
	}
	t.Setenv("TRAE_HOME", "~/trae-home")
	home, _ := os.UserHomeDir()
	if got := Trae.Home(); got != filepath.Join(home, "trae-home") {
		t.Fatalf("Trae.Home = %q, want %q", got, filepath.Join(home, "trae-home"))
	}
}

func TestBrandHomeDefaultLayout(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", "/fakehome")
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", `C:\fakehome`)
	}
	got := Codex.Home()
	want := filepath.Join("/fakehome", ".codex")
	if got != want {
		t.Fatalf("Codex.Home = %q want %q", got, want)
	}
}

func TestHomeFromConfiguredWins(t *testing.T) {
	t.Setenv("CODEX_HOME", "/env/wins")
	if got := Codex.HomeFrom("/configured"); got != "/configured" {
		t.Fatalf("configured = %q", got)
	}
	if got := Codex.HomeFrom("  "); got != "/env/wins" {
		t.Fatalf("empty config should fall back to env, got %q", got)
	}
}

func TestFindRolloutsScansSessionsAndArchived(t *testing.T) {
	root := t.TempDir()
	day := filepath.Join(root, "sessions", "2026", "01", "02")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{
		filepath.Join(day, "rollout-2026-01-02T03-04-05-11111111-2222-3333-4444-555555555555.jsonl"),
		filepath.Join(day, "rollout-2026-01-02T03-05-00-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.jsonl"),
	}
	arch := filepath.Join(root, "archived_sessions")
	if err := os.MkdirAll(arch, 0o755); err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(arch, "rollout-2026-01-01T00-00-00-99999999-8888-7777-6666-555555555555.jsonl"))
	for _, f := range files {
		if err := os.WriteFile(f, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A non-rollout file must be ignored.
	if err := os.WriteFile(filepath.Join(day, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := FindRollouts(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("found %d rollouts: %v", len(got), got)
	}
	// Sorted and deduped; IDs extract.
	ids := map[string]bool{}
	for _, p := range got {
		ids[RolloutID(p)] = true
	}
	for _, want := range []string{
		"11111111-2222-3333-4444-555555555555",
		"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"99999999-8888-7777-6666-555555555555",
	} {
		if !ids[want] {
			t.Errorf("missing id %s in %v", want, got)
		}
	}
}

func TestPathHelpersAndWindowsPrefix(t *testing.T) {
	h := "/home/u/.codex"
	if HistoryFile(h) != filepath.Join(h, "history.jsonl") {
		t.Fatal("history file path")
	}
	if SessionIndexFile(h) != filepath.Join(h, "session_index.jsonl") {
		t.Fatal("session index path")
	}
	if !strings.Contains(DayGlob(h), filepath.Join("sessions", "*", "*", "*")) {
		t.Fatalf("day glob = %q", DayGlob(h))
	}

	cases := map[string]string{
		`\\?\C:\Users\u\.codex\sessions\a.jsonl`: `C:\Users\u\.codex\sessions\a.jsonl`,
		`//?/C:/Users/u/.codex/sessions/a.jsonl`: `C:/Users/u/.codex/sessions/a.jsonl`,
		`\\?\UNC\server\share\f.jsonl`:           `\\server\share\f.jsonl`,
		`//?/UNC/server/share/f.jsonl`:           `//server/share/f.jsonl`,
		"/plain/path.jsonl":                      "/plain/path.jsonl",
	}
	for in, want := range cases {
		if got := StripWinExtendedPath(in); got != want {
			t.Errorf("StripWinExtendedPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlashRoundTrip(t *testing.T) {
	p := filepath.Join("a", "b", "c.jsonl")
	s := ToSlash(p)
	if strings.Contains(s, string(os.PathSeparator)) && runtime.GOOS != "windows" {
		// On POSIX separator is '/', ToSlash is identity.
	}
	if FromSlash(s) != p {
		t.Fatalf("round trip %q -> %q -> %q", p, s, FromSlash(s))
	}
}
