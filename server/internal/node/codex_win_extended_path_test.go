package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStripWinExtendedPath(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{`\\?\C:\Users\dev\.codex\sessions\rollout.jsonl`, `C:\Users\dev\.codex\sessions\rollout.jsonl`},
		{`\\?\c:\Users\dev\.persona\assistant`, `c:\Users\dev\.persona\assistant`},
		{`\\?\C:\`, `C:\`},
		{`\\?\UNC\files\share\.codex\sessions\rollout.jsonl`, `\\files\share\.codex\sessions\rollout.jsonl`},
		{`\\?\unc\files\share`, `\\files\share`},
		{`\\?\UNC/files/share/dir/rollout.jsonl`, `\\files\share\dir\rollout.jsonl`},
		{`//?/C:/Users/dev/.codex/sessions/rollout.jsonl`, `C:/Users/dev/.codex/sessions/rollout.jsonl`},
		{`//?/UNC/files/share/.codex/sessions/rollout.jsonl`, `//files/share/.codex/sessions/rollout.jsonl`},
		// Non-DOS verbatim / device / malformed / Unix paths must stay untouched so callers fail closed.
		{`\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\Users\dev`, `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\Users\dev`},
		{`\\?\GLOBALROOT\Device\HarddiskVolume1\Users\dev`, `\\?\GLOBALROOT\Device\HarddiskVolume1\Users\dev`},
		{`\\?\C:`, `\\?\C:`},
		{`\\?\C:relative\foo`, `\\?\C:relative\foo`},
		{`\\?\UNC\?\C:\Users\dev`, `\\?\UNC\?\C:\Users\dev`},
		{`\\?\UNC\.\Volume{1234}\foo`, `\\?\UNC\.\Volume{1234}\foo`},
		{`\\?\UNC\files`, `\\?\UNC\files`},
		{`\\?\UNC\files\`, `\\?\UNC\files\`},
		{`\\?\UNC\files\..\other`, `\\?\UNC\files\..\other`},
		{`\\.\pipe\codex`, `\\.\pipe\codex`},
		{`/Users/dev/.codex/sessions/rollout.jsonl`, `/Users/dev/.codex/sessions/rollout.jsonl`},
		{`C:\Users\dev\.codex\sessions\rollout.jsonl`, `C:\Users\dev\.codex\sessions\rollout.jsonl`},
		{"", ""},
	} {
		if got := stripWinExtendedPath(tc.in); got != tc.want {
			t.Errorf("stripWinExtendedPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCodexSameOrCompressedRolloutPathWinExtended(t *testing.T) {
	const (
		home      = `C:\Users\dev\.codex`
		plain     = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-01961234-5678-7000-8000-000000000001.jsonl`
		verbatim  = `\\?\` + plain
		zst       = plain + ".zst"
		uncHome   = `\\files\share\.codex`
		uncPlain  = `\\files\share\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-01961234-5678-7000-8000-000000000001.jsonl`
		uncVerb   = `\\?\UNC\files\share\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-01961234-5678-7000-8000-000000000001.jsonl`
		guidPath  = `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\Users\dev\.codex\sessions\rollout.jsonl`
		plainPath = `Volume{01234567-89ab-cdef-0123-456789abcdef}\Users\dev\.codex\sessions\rollout.jsonl`
	)

	if !sameOrCompressedRolloutPath(plain, verbatim, home, home) {
		t.Fatalf("expected verbatim rollout path %q to match registered %q", verbatim, plain)
	}
	if !sameOrCompressedRolloutPath(zst, verbatim, home, home) {
		t.Fatalf("expected verbatim .jsonl %q to match compressed %q", verbatim, zst)
	}
	if !sameOrCompressedRolloutPath(verbatim, plain, home, home) {
		t.Fatalf("expected registered verbatim %q to match plain %q", verbatim, plain)
	}
	if !sameOrCompressedRolloutPath(uncPlain, uncVerb, uncHome, uncHome) {
		t.Fatalf("expected verbatim UNC %q to match %q", uncVerb, uncPlain)
	}
	if sameOrCompressedRolloutPath(plainPath, guidPath, home, home) {
		t.Fatalf("volume GUID verbatim path %q must not be stripped into %q", guidPath, plainPath)
	}
}

func TestCodexResolveRolloutPathStripsWinExtended(t *testing.T) {
	const (
		plain    = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-01961234-5678-7000-8000-000000000002.jsonl`
		verbatim = `\\?\` + plain
		zst      = plain + ".zst"
	)

	tmp := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(tmp, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		t.Fatal(err)
	}

	pass := newCodexListPass()
	pass.statPath = func(p string) (os.FileInfo, error) {
		if p == plain {
			return info, nil
		}
		return nil, os.ErrNotExist
	}
	got, err := resolveCodexRolloutPath(verbatim, pass)
	if err != nil || got != plain {
		t.Fatalf("resolveCodexRolloutPath(%q) = (%q, %v), want (%q, nil)", verbatim, got, err, plain)
	}

	zstPass := newCodexListPass()
	zstPass.statPath = func(p string) (os.FileInfo, error) {
		if p == zst {
			return info, nil
		}
		return nil, os.ErrNotExist
	}
	got, err = resolveCodexRolloutPath(verbatim, zstPass)
	if err != nil || got != zst {
		t.Fatalf("resolveCodexRolloutPath(%q) compressed = (%q, %v), want (%q, nil)", verbatim, got, err, zst)
	}
}

func TestCodexRegisterCanonicalHealsWinExtendedPath(t *testing.T) {
	const (
		thread   = "01961234-5678-7000-8000-000000000003"
		plain    = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-` + thread + `.jsonl`
		verbatim = `\\?\` + plain
	)

	n := remoteTestNode(t)
	home := n.codexHome()

	// 1. Registering a \\?\ path directly stores the unprefixed path.
	id := n.registerCanonicalCodex(home, thread, verbatim)
	if id == "" {
		t.Fatal("registerCanonicalCodex returned empty id")
	}
	if src, ok := n.codexSource(id); !ok || src.path != plain {
		t.Fatalf("registered path = %q (ok=%v), want %q", src.path, ok, plain)
	}

	// 2. If an older entry already held \\?\..., re-registering the normal path heals it instead of letting
	//    the '\\' (0x5C) > 'C' (0x43) tiebreaker keep the verbatim prefix.
	n.codices.mu.Lock()
	n.codices.threads[id] = codexSource{home: home, thread: thread, path: verbatim}
	n.codices.mu.Unlock()

	if gotID := n.registerCanonicalCodex(home, thread, plain); gotID != id {
		t.Fatalf("registerCanonicalCodex id = %q, want %q", gotID, id)
	}
	if src, ok := n.codexSource(id); !ok || src.path != plain {
		t.Fatalf("healed path = %q (ok=%v), want %q", src.path, ok, plain)
	}

	// 3. Even an empty-path refresh heals a previously prefixed entry.
	n.codices.mu.Lock()
	n.codices.threads[id] = codexSource{home: home, thread: thread, path: verbatim}
	n.codices.mu.Unlock()

	n.registerCanonicalCodex(home, thread, "")
	if src, ok := n.codexSource(id); !ok || src.path != plain {
		t.Fatalf("empty-path refresh healed path = %q (ok=%v), want %q", src.path, ok, plain)
	}
}

func TestCodexSessionScopeAndRealPathStripWinExtended(t *testing.T) {
	const (
		plain    = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-01961234-5678-7000-8000-000000000004.jsonl`
		verbatim = `\\?\` + plain
	)

	pass := newCodexListPass()
	pass.evalPath = func(p string) (string, error) {
		if p == plain || p == verbatim {
			// Simulate Windows EvalSymlinks preserving or returning a \\?\ prefix.
			return verbatim, nil
		}
		return "", os.ErrNotExist
	}

	if got := sessionScopePathIn(verbatim, pass); got != plain {
		t.Fatalf("sessionScopePathIn(%q) = %q, want %q", verbatim, got, plain)
	}
	if got := realPathIn(verbatim, pass); got != plain {
		t.Fatalf("realPathIn(%q) = %q, want %q", verbatim, got, plain)
	}
}

func TestCodexReadRolloutMetaAndScopeCwdStripWinExtended(t *testing.T) {
	const (
		thread   = "01961234-5678-7000-8000-000000000005"
		plainCwd = `C:\Users\dev\.persona\assistant`
		verbCwd  = `\\?\` + plainCwd
	)

	rollout := filepath.Join(t.TempDir(), "rollout-2026-12-14T10-00-00-"+thread+".jsonl")
	line := fmt.Sprintf(`{"timestamp":"2026-12-14T10:00:00Z","type":"session_meta","payload":{"id":%q,"cwd":%q,"originator":"persona","source":"vscode"}}`+"\n", thread, verbCwd)
	if err := os.WriteFile(rollout, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	meta, whole := readRolloutMeta(rollout)
	if !whole || !meta.valid {
		t.Fatalf("readRolloutMeta failed: meta=%+v whole=%v", meta, whole)
	}
	if meta.cwd != plainCwd {
		t.Fatalf("readRolloutMeta cwd = %q, want %q", meta.cwd, plainCwd)
	}
	if got := scopeTranscriptCwd(strings.NewReader(line)); got != plainCwd {
		t.Fatalf("scopeTranscriptCwd = %q, want %q", got, plainCwd)
	}
}

func TestCodexReadThreadsStripsWinExtendedPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell shim test; Windows covered by real sqlite/filesystem tests")
	}
	const (
		thread      = "01961234-5678-7000-8000-000000000006"
		plainPath   = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-` + thread + `.jsonl`
		verbPath    = `\\?\` + plainPath
		plainCwd    = `C:\Users\dev\.persona\assistant`
		verbCwd     = `\\?\` + plainCwd
		updatedAtMs = 1797271200000
	)

	binDir := t.TempDir()
	fakeSQLite := filepath.Join(binDir, "sqlite3")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '[{\"id\":%q,\"rolloutPath\":%q,\"title\":\"Assistant\",\"cwd\":%q,\"source\":\"vscode\",\"originator\":\"persona\",\"updatedAtMs\":%d}]'\n",
		thread, verbPath, verbCwd, updatedAtMs)
	if err := os.WriteFile(fakeSQLite, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	prevLookPath := codexSQLiteLookPath
	codexSQLiteLookPath = func(file string) (string, error) {
		if file == "sqlite3" {
			return fakeSQLite, nil
		}
		return prevLookPath(file)
	}
	codexSQLiteResolver.Reset()
	t.Cleanup(func() {
		codexSQLiteLookPath = prevLookPath
		codexSQLiteResolver.Reset()
	})

	dbPath := filepath.Join(t.TempDir(), "state_5.sqlite")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	rows, err := readCodexThreads(context.Background(), dbPath, "1=1")
	if err != nil {
		t.Fatalf("readCodexThreads: %v", err)
	}
	row, ok := rows[thread]
	if !ok {
		t.Fatalf("thread %s missing from rows: %+v", thread, rows)
	}
	if row.RolloutPath != plainPath {
		t.Fatalf("RolloutPath = %q, want %q", row.RolloutPath, plainPath)
	}
	if row.Cwd != plainCwd {
		t.Fatalf("Cwd = %q, want %q", row.Cwd, plainCwd)
	}
}

func TestCodexRegisterAppThreadsHealsWinExtendedRegistryEntry(t *testing.T) {
	const (
		thread   = "01961234-5678-7000-8000-000000000007"
		plain    = `C:\Users\dev\.codex\sessions\2026\12\14\rollout-2026-12-14T10-00-00-` + thread + `.jsonl`
		verbatim = `\\?\` + plain
	)

	n := remoteTestNode(t)
	home := n.codexHome()
	id := codexSourceID(home, thread, n.codexInventory().LegacyHome)

	// Seed an un-normalized registry entry and a cached SQLite row still holding \\?\...
	n.codices.mu.Lock()
	n.codices.threads[id] = codexSource{home: home, thread: thread, path: verbatim}
	n.codices.mu.Unlock()

	codexAppDBs.Lock()
	prev := codexAppDBs.byHome[home]
	codexAppDBs.byHome[home] = &codexAppDB{
		at:       time.Now(),
		realHome: home,
		gen:      1,
		byID: map[string]codexAppThread{
			thread: {ID: thread, RolloutPath: verbatim, Originator: "persona", Source: "vscode"},
		},
	}
	codexAppDBs.Unlock()
	t.Cleanup(func() {
		codexAppDBs.Lock()
		if prev == nil {
			delete(codexAppDBs.byHome, home)
		} else {
			codexAppDBs.byHome[home] = prev
		}
		codexAppDBs.Unlock()
	})

	tmp := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(tmp, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		t.Fatal(err)
	}
	pass := newCodexListPass()
	pass.statPath = func(p string) (os.FileInfo, error) {
		if p == plain {
			return info, nil
		}
		return nil, os.ErrNotExist
	}

	n.registerCodexAppThreads(home, pass)

	if src, ok := n.codexSource(id); !ok || src.path != plain {
		t.Fatalf("after registerCodexAppThreads, path = %q (ok=%v), want %q", src.path, ok, plain)
	}
}
