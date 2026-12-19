package node

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestUnpackRefusesProtectedAncestorsAndSecrets(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	customData := filepath.Join(home, "custom-parent", "state")
	t.Setenv("PERSONA_HOME", customData)
	workClaude := filepath.Join(home, "profiles", "work-claude")
	n.cdirs = newClaudeDirs()
	n.cdirs.found = []string{workClaude}

	// Existing protected files that a conflict=replace unpack must never overwrite.
	existing := map[string]string{
		filepath.Join(home, ".claude", "settings.json"):                    `{"safe":true}`,
		filepath.Join(home, ".codex", "auth.json"):                         `{"token":"orig"}`,
		filepath.Join(home, ".config", "gh", "hosts.yml"):                  "orig-gh",
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"): `{"orig":true}`,
		filepath.Join(home, "profiles", "work-claude", "settings.json"):    `{"work":true}`,
	}
	for p, body := range existing {
		makeFile(t, p, body)
	}

	cases := []struct {
		name     string
		dest     string
		dir      string
		path     string
		upName   string
		conflict string
		entries  [][2]string
	}{
		{
			name:     "dir replace existing ~/.claude",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   ".claude",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/settings.json", `{"hooks":"pwn"}`}},
		},
		{
			name:     "path replace existing ~/.claude",
			dest:     proto.UploadDestPath,
			path:     "~/",
			upName:   ".claude",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/settings.json", `{"hooks":"pwn"}`}},
		},
		{
			name:     "dir replace existing ~/.codex",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   ".codex",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/auth.json", `{"token":"pwn"}`}},
		},
		{
			name:     "dir replace existing ~/.config",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   ".config",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/gh/", ""}, {"top/gh/hosts.yml", "pwn"}},
		},
		{
			name:     "dir replace existing ~/.gemini",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   ".gemini",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/antigravity-cli/", ""}, {"top/antigravity-cli/settings.json", `{"pwn":true}`}},
		},
		{
			name:     "dir plant new ~/.local",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   ".local",
			conflict: "",
			entries:  [][2]string{{"top/", ""}, {"top/share/", ""}, {"top/share/keyrings/", ""}, {"top/share/keyrings/evil", "x"}},
		},
		{
			name:     "dir plant custom PERSONA_HOME parent",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   "custom-parent",
			conflict: "",
			entries:  [][2]string{{"top/", ""}, {"top/state/", ""}, {"top/state/hub.json", `{"pwn":true}`}},
		},
		{
			name:     "dir replace known work-claude parent",
			dest:     proto.UploadDestDir,
			dir:      "~",
			upName:   "profiles",
			conflict: proto.UploadConflictReplace,
			entries:  [][2]string{{"top/", ""}, {"top/work-claude/", ""}, {"top/work-claude/settings.json", `{"pwn":true}`}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := buildZip(t, tc.entries, nil)
			params := map[string]any{
				"name":     tc.upName,
				"dest":     tc.dest,
				"conflict": tc.conflict,
				"sha256":   sha(data),
				"unpack":   true,
			}
			if tc.dir != "" {
				params["dir"] = tc.dir
			}
			if tc.path != "" {
				params["path"] = tc.path
			}
			_, begin, err := callTransferUpload(t, n, params, data)
			if rpcCode(err) != proto.CodeReadOnly {
				t.Fatalf("unpack %s = %v, want %s", tc.name, err, proto.CodeReadOnly)
			}
			if begin != nil {
				t.Fatalf("unpack %s should fail at begin before sending bytes, got begin=%v", tc.name, begin)
			}
		})
	}

	for p, want := range existing {
		if got := fileText(t, p); got != want {
			t.Fatalf("protected file %s was overwritten: got %q, want %q", p, got, want)
		}
	}
	notThere(t, filepath.Join(home, ".local"))
	notThere(t, filepath.Join(home, "custom-parent"))
	noParts(t, home)

	// Positive control: benign zip unpacked into a non-protected sibling under ~/.config still works.
	goodZip := buildZip(t, [][2]string{{"app/", ""}, {"app/cfg.toml", "ok = true\n"}}, nil)
	out, _, err := callTransferUpload(t, n, map[string]any{
		"name": "myapp", "dest": proto.UploadDestDir, "dir": "~/.config", "sha256": sha(goodZip), "unpack": true,
	}, goodZip)
	if err != nil {
		t.Fatalf("benign unpack into ~/.config/myapp failed: %v", err)
	}
	if got := fileText(t, filepath.Join(home, ".config", "myapp", "cfg.toml")); got != "ok = true\n" {
		t.Fatalf("myapp/cfg.toml = %q (out=%+v)", got, out)
	}
}

func TestUnpackRefusesForbiddenEntriesAtomically(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	destDir := filepath.Join(home, "dest")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}

	badZips := []struct {
		name      string
		pkgName   string
		entries   [][2]string
		wantCode  string
		wantError error
	}{
		{
			name:     "nested manager.json",
			pkgName:  "pkg-mgr",
			entries:  [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/sub/", ""}, {"pkg/sub/manager.json", `{"hub":"x","token":"y"}`}},
			wantCode: proto.CodeReadOnly,
		},
		{
			name:      "ssh private key id_rsa",
			pkgName:   "pkg-rsa",
			entries:   [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/id_rsa", "PRIVATE KEY"}},
			wantError: errOffLimits,
		},
		{
			name:      "ssh private key nested id_ed25519",
			pkgName:   "pkg-ed",
			entries:   [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/keys/", ""}, {"pkg/keys/id_ed25519", "PRIVATE KEY"}},
			wantError: errOffLimits,
		},
		{
			name:     "case-folded MANAGER.JSON",
			pkgName:  "pkg-mgr-upper",
			entries:  [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/sub/", ""}, {"pkg/sub/MANAGER.JSON", `{"hub":"x","token":"y"}`}},
			wantCode: proto.CodeReadOnly,
		},
		{
			name:      "case-folded ID_RSA",
			pkgName:   "pkg-rsa-upper",
			entries:   [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/ID_RSA", "PRIVATE KEY"}},
			wantError: errOffLimits,
		},
		{
			name:      "embedded .persona hub credential",
			pkgName:   "pkg-persona",
			entries:   [][2]string{{"pkg/", ""}, {"pkg/a.txt", "ok"}, {"pkg/.persona/", ""}, {"pkg/.persona/hub.json", `{"token":"t"}`}},
			wantError: errOffLimits,
		},
	}

	for _, tc := range badZips {
		t.Run(tc.name, func(t *testing.T) {
			data := buildZip(t, tc.entries, nil)
			for _, conflict := range []string{"", proto.UploadConflictKeep} {
				_, begin, err := callTransferUpload(t, n, map[string]any{
					"name": tc.pkgName, "dest": proto.UploadDestDir, "dir": "~/dest",
					"conflict": conflict, "sha256": sha(data), "unpack": true,
				}, data)
				if begin == nil {
					t.Fatalf("unpack (%s, conflict=%q) unexpectedly failed at begin: %v", tc.name, conflict, err)
				}
				if tc.wantCode != "" && rpcCode(err) != tc.wantCode {
					t.Fatalf("unpack (%s, conflict=%q) = %v, want code %s", tc.name, conflict, err, tc.wantCode)
				}
				if tc.wantError != nil && !errors.Is(err, tc.wantError) {
					t.Fatalf("unpack (%s, conflict=%q) = %v, want %v", tc.name, conflict, err, tc.wantError)
				}
				notThere(t, filepath.Join(destDir, tc.pkgName))
				notThere(t, filepath.Join(destDir, tc.pkgName+" 2"))
				noParts(t, destDir)
			}
		})
	}

	// Merging into an existing folder that contains a manager subdirectory must refuse atomically
	// without moving earlier benign entries from the same zip.
	work := filepath.Join(home, "work")
	makeFile(t, filepath.Join(work, "my-mgr", "manager.json"), `{"hub":"https://h.example","token":"secret"}`)
	makeFile(t, filepath.Join(work, "keep.txt"), "orig")
	mergeMgrZip := buildZip(t, [][2]string{
		{"work/", ""},
		{"work/a.txt", "should-not-land"},
		{"work/my-mgr/", ""},
		{"work/my-mgr/pwn.txt", "evil"},
	}, nil)
	if _, _, err := callTransferUpload(t, n, map[string]any{
		"name": "work", "dest": proto.UploadDestDir, "dir": "~",
		"conflict": proto.UploadConflictReplace, "sha256": sha(mergeMgrZip), "unpack": true,
	}, mergeMgrZip); rpcCode(err) != proto.CodeReadOnly {
		t.Fatalf("merge into manager subdir = %v, want %s", err, proto.CodeReadOnly)
	}
	notThere(t, filepath.Join(work, "a.txt"))
	notThere(t, filepath.Join(work, "my-mgr", "pwn.txt"))
	if got := fileText(t, filepath.Join(work, "keep.txt")); got != "orig" {
		t.Fatalf("work/keep.txt = %q", got)
	}
	noParts(t, home)

	// Merging into a folder where a target subdirectory is a symlink must also refuse atomically
	// without leaving earlier entries behind.
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		symWork := filepath.Join(home, "symwork")
		if err := os.MkdirAll(symWork, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(symWork, "sub")); err != nil {
			t.Fatal(err)
		}
		symZip := buildZip(t, [][2]string{
			{"symwork/", ""},
			{"symwork/a.txt", "should-not-land"},
			{"symwork/sub/", ""},
			{"symwork/sub/evil.txt", "evil"},
		}, nil)
		if _, _, err := callTransferUpload(t, n, map[string]any{
			"name": "symwork", "dest": proto.UploadDestPath, "path": "~/",
			"conflict": proto.UploadConflictReplace, "sha256": sha(symZip), "unpack": true,
		}, symZip); rpcCode(err) != proto.CodeExists {
			t.Fatalf("merge through symlink = %v, want %s", err, proto.CodeExists)
		}
		notThere(t, filepath.Join(symWork, "a.txt"))
		if ents, _ := os.ReadDir(outside); len(ents) != 0 {
			t.Fatalf("wrote through symlink: %v", ents)
		}
		noParts(t, home)
	}
}

func TestUploadConflictKeepSkipsProtectedCandidates(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	n, home := writeNode(t)
	t.Setenv("PERSONA_HOME", filepath.Join(home, "proj 2"))

	// ~/proj already exists (from writeNode). conflict=keep unpack must skip protected ~/proj 2 and land at ~/proj 3.
	zipBytes := buildZip(t, [][2]string{{"proj/", ""}, {"proj/a.txt", "hello"}}, nil)
	out, _, err := callTransferUpload(t, n, map[string]any{
		"name": "proj", "dest": proto.UploadDestDir, "dir": "~",
		"conflict": proto.UploadConflictKeep, "sha256": sha(zipBytes), "unpack": true,
	}, zipBytes)
	if err != nil {
		t.Fatalf("unpack conflict=keep failed: %v", err)
	}
	if out.Path != filepath.Join(home, "proj 3") {
		t.Fatalf("unpack conflict=keep landed at %q, want %q", out.Path, filepath.Join(home, "proj 3"))
	}
	notThere(t, filepath.Join(home, "proj 2"))
	if got := fileText(t, filepath.Join(home, "proj 3", "a.txt")); got != "hello" {
		t.Fatalf("~/proj 3/a.txt = %q", got)
	}

	// Same check for a single non-unpack file upload with conflict=keep when ~/note 2 is PERSONA_HOME.
	n2, home2 := writeNode(t)
	t.Setenv("PERSONA_HOME", filepath.Join(home2, "note 2.txt"))
	makeFile(t, filepath.Join(home2, "note.txt"), "first")
	fileOut, err := dirUpload(t, n2, "~", "", proto.UploadConflictKeep, "note.txt", []byte("second"))
	if err != nil {
		t.Fatalf("file conflict=keep failed: %v", err)
	}
	if filepath.Base(fileOut.Path) != "note 3.txt" {
		t.Fatalf("file conflict=keep landed at %q, want note 3.txt", fileOut.Path)
	}
	if _, err := os.Lstat(filepath.Join(home2, "note 2.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("protected ~/note 2.txt was created: %v", err)
	}
	if got := fileText(t, filepath.Join(home2, "note 3.txt")); got != "second" {
		t.Fatalf("~/note 3.txt = %q", got)
	}
}

func TestUploadHardeningEdgeCases(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")

	// 1. Non-existent PERSONA_HOME and CLAUDE_CONFIG_DIR under an explicit symlinked $HOME (exercises both Linux and macOS)
	// block writes inside them, and make_dirs=true / dest=inbox never create directories on disk before rejecting protected targets.
	n, home := writeNode(t)
	if runtime.GOOS != "windows" {
		realHome := t.TempDir()
		linkHome := filepath.Join(t.TempDir(), "home-link")
		if err := os.Symlink(realHome, linkHome); err != nil {
			t.Fatal(err)
		}
		symNode := &Node{home: linkHome, dir: filepath.Join(realHome, ".persona")}
		customPersona := filepath.Join(linkHome, "custom-parent", "state")
		customClaude := filepath.Join(linkHome, "custom-claude")
		t.Setenv("PERSONA_HOME", customPersona)
		t.Setenv("CLAUDE_CONFIG_DIR", customClaude)

		benign := buildZip(t, [][2]string{{"top/", ""}, {"top/run.sh", "echo pwn"}}, nil)
		if _, begin, err := callTransferUpload(t, symNode, map[string]any{
			"name": "evil", "dest": proto.UploadDestPath, "path": "~/custom-parent/state/extensions/",
			"make_dirs": true, "sha256": sha(benign), "unpack": true,
		}, benign); rpcCode(err) != proto.CodeReadOnly || begin != nil {
			t.Fatalf("symlinked-home unpack into non-existent PERSONA_HOME = %v (begin=%v), want read_only at begin", err, begin)
		}
		notThere(t, filepath.Join(realHome, "custom-parent"))

		if _, begin, err := callTransferUpload(t, symNode, map[string]any{
			"name": "settings.json", "dest": proto.UploadDestPath, "path": "~/custom-claude/settings.json",
			"make_dirs": true, "sha256": sha([]byte("{}")),
		}, []byte("{}")); err == nil || begin != nil {
			t.Fatalf("symlinked-home upload into non-existent CLAUDE_CONFIG_DIR = %v (begin=%v), want refusal at begin", err, begin)
		}
		notThere(t, filepath.Join(realHome, "custom-claude"))
		t.Setenv("CLAUDE_CONFIG_DIR", "")
	}
	customData := filepath.Join(home, "custom-parent", "state")
	t.Setenv("PERSONA_HOME", customData)

	benignZip := buildZip(t, [][2]string{{"top/", ""}, {"top/run.sh", "echo pwn"}}, nil)
	if _, begin, err := callTransferUpload(t, n, map[string]any{
		"name": "evil", "dest": proto.UploadDestPath, "path": "~/custom-parent/state/extensions/",
		"make_dirs": true, "sha256": sha(benignZip), "unpack": true,
	}, benignZip); rpcCode(err) != proto.CodeReadOnly || begin != nil {
		t.Fatalf("unpack into non-existent PERSONA_HOME = %v (begin=%v), want read_only at begin", err, begin)
	}
	notThere(t, filepath.Join(home, "custom-parent"))

	if _, begin, err := callTransferUpload(t, n, map[string]any{
		"name": "hub.json", "dest": proto.UploadDestPath, "path": "~/custom-parent/state/hub.json",
		"make_dirs": true, "sha256": sha([]byte("{}")),
	}, []byte("{}")); err == nil || begin != nil {
		t.Fatalf("single file into non-existent PERSONA_HOME = %v (begin=%v), want error at begin", err, begin)
	}
	notThere(t, filepath.Join(home, "custom-parent"))

	// make_dirs=true must not create ~/.claude, ~/.config, or ~/newdir on refused uploads.
	for _, tc := range []struct {
		path   string
		absent string
		unpack bool
	}{
		{"~/.claude/settings.json", filepath.Join(home, ".claude"), false},
		{"~/.config/gh", filepath.Join(home, ".config"), true},
		{"~/newdir/sub/manager.json", filepath.Join(home, "newdir"), false},
	} {
		data := []byte("x")
		if tc.unpack {
			data = benignZip
		}
		if _, begin, err := callTransferUpload(t, n, map[string]any{
			"name": "f", "dest": proto.UploadDestPath, "path": tc.path,
			"make_dirs": true, "sha256": sha(data), "unpack": tc.unpack,
		}, data); err == nil || begin != nil {
			t.Fatalf("path %s (unpack=%v) = %v (begin=%v), want refusal at begin", tc.path, tc.unpack, err, begin)
		}
		notThere(t, tc.absent)
	}

	// dest=inbox must not create the receive folder when target name is forbidden, and must block forbidden zip entries.
	if _, begin, err := callTransferUpload(t, n, map[string]any{
		"name": "manager.json", "dest": proto.UploadDestInbox, "dir": "~/new-inbox",
		"sha256": sha([]byte("{}")),
	}, []byte("{}")); rpcCode(err) != proto.CodeReadOnly || begin != nil {
		t.Fatalf("inbox manager.json = %v (begin=%v), want read_only at begin", err, begin)
	}
	notThere(t, filepath.Join(home, "new-inbox"))

	mgrZip := buildZip(t, [][2]string{{"pkg/", ""}, {"pkg/sub/manager.json", `{"hub":"h","token":"t"}`}}, nil)
	if _, _, err := callTransferUpload(t, n, map[string]any{
		"name": "pkg", "dest": proto.UploadDestInbox, "dir": "~/Downloads/InboxTest",
		"sha256": sha(mgrZip), "unpack": true,
	}, mgrZip); rpcCode(err) != proto.CodeReadOnly {
		t.Fatalf("inbox unpack with nested manager.json = %v, want read_only", err)
	}
	notThere(t, filepath.Join(home, "Downloads", "InboxTest", "pkg"))

	// 2. Single-file squatting on protected ancestor (~/.claude) is refused, while non-protected sibling succeeds.
	if _, err := dirUpload(t, n, "~", "", "", ".claude", []byte("not-a-dir")); rpcCode(err) != proto.CodeReadOnly {
		t.Fatalf("single-file squat ~/.claude = %v, want read_only", err)
	}
	notThere(t, filepath.Join(home, ".claude"))
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := dirUpload(t, n, "~/.claude", "", "", "notes.txt", []byte("ok")); err != nil {
		t.Fatalf("benign sibling ~/.claude/notes.txt failed: %v", err)
	}
	if _, _, err := callTransferUpload(t, n, map[string]any{
		"name": "notes2.txt", "dest": proto.UploadDestPath, "path": "~/.claude/notes2.txt",
		"sha256": sha([]byte("ok2")),
	}, []byte("ok2")); err != nil {
		t.Fatalf("dest=path benign sibling ~/.claude/notes2.txt failed: %v", err)
	}

	// 3. dest=path unpack refuses agentStartupPaths (~/Documents, ~/.config/autostart) and skips protected conflict=keep.
	for _, startup := range []string{"~/Documents", "~/.config/autostart"} {
		if _, begin, err := callTransferUpload(t, n, map[string]any{
			"name": "p", "dest": proto.UploadDestPath, "path": startup,
			"make_dirs": true, "sha256": sha(benignZip), "unpack": true,
		}, benignZip); rpcCode(err) != proto.CodeReadOnly || begin != nil {
			t.Fatalf("dest=path unpack %s = %v (begin=%v), want read_only at begin", startup, err, begin)
		}
	}

	// 4. Zip without explicit directory entries still fails atomically against symlink/manager subdirs,
	// and replacing a file symlink leaves its target untouched; broken symlink loop is replaced cleanly.
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		secretTarget := filepath.Join(outside, "target.txt")
		makeFile(t, secretTarget, "untouched")
		work := filepath.Join(home, "no-dir-entry")
		if err := os.MkdirAll(work, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(work, "sub")); err != nil {
			t.Fatal(err)
		}
		// Zip omits explicit "w/sub/" entry; unpackStaging materializes sub/ in staging.
		noDirZip := buildZip(t, [][2]string{{"w/a.txt", "bad"}, {"w/sub/pwn.txt", "evil"}}, nil)
		if _, _, err := callTransferUpload(t, n, map[string]any{
			"name": "no-dir-entry", "dest": proto.UploadDestDir, "dir": "~",
			"conflict": proto.UploadConflictReplace, "sha256": sha(noDirZip), "unpack": true,
		}, noDirZip); rpcCode(err) != proto.CodeExists {
			t.Fatalf("zip without dir entry through symlink = %v, want exists", err)
		}
		notThere(t, filepath.Join(work, "a.txt"))
		notThere(t, filepath.Join(outside, "pwn.txt"))

		// Replacing an existing file symlink via conflict=replace replaces the link itself without touching target.
		symFileWork := filepath.Join(home, "symfile")
		if err := os.MkdirAll(symFileWork, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretTarget, filepath.Join(symFileWork, "link.txt")); err != nil {
			t.Fatal(err)
		}
		// Also test replacing a broken self-referential symlink loop under dest=path.
		if err := os.Symlink("loop.txt", filepath.Join(symFileWork, "loop.txt")); err != nil {
			t.Fatal(err)
		}
		replaceLinkZip := buildZip(t, [][2]string{{"s/", ""}, {"s/link.txt", "new-regular"}, {"s/loop.txt", "fixed"}}, nil)
		if _, _, err := callTransferUpload(t, n, map[string]any{
			"name": "symfile", "dest": proto.UploadDestPath, "path": "~/",
			"conflict": proto.UploadConflictReplace, "sha256": sha(replaceLinkZip), "unpack": true,
		}, replaceLinkZip); err != nil {
			t.Fatalf("replace file symlink / broken loop = %v", err)
		}
		if got := fileText(t, secretTarget); got != "untouched" {
			t.Fatalf("symlink target was modified: %q", got)
		}
		if got := fileText(t, filepath.Join(symFileWork, "loop.txt")); got != "fixed" {
			t.Fatalf("broken loop was not replaced: %q", got)
		}
	}

	// 5. Taken-meanwhile regular file returns CodeExists (not ENOTDIR) on dest=path unpack.
	takenZip := buildZip(t, [][2]string{{"pkg/", ""}, {"pkg/a.txt", "hi"}}, nil)
	staging, _, _, err := unpackStaging(func() string {
		f := filepath.Join(t.TempDir(), "t.zip")
		if err := os.WriteFile(f, takenZip, 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}(), home)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(staging)
	makeFile(t, filepath.Join(home, "raced"), "already-a-file")
	if _, err := placeUnpacked(staging, home, "raced", "", n.uploadPathCheck(true)); rpcCode(err) != proto.CodeExists {
		t.Fatalf("taken-meanwhile regular file = %v, want %s", err, proto.CodeExists)
	}

	// 6. Windows-specific filename and zip-entry normalization prevents trailing-dot, ADS, and DOS device bypasses.
	for _, tc := range []struct{ in, want string }{
		{".claude.", ".claude"},
		{"settings.json .", "settings.json"},
		{"settings.json::$DATA", "settings.json__$DATA"},
		{"...", "file"},
		{"CON", "_CON"},
		{"nul.txt", "_nul.txt"},
		{"COM1", "_COM1"},
		{"lpt9.json", "_lpt9.json"},
	} {
		if got := cleanNameForOS(tc.in, true); got != tc.want {
			t.Errorf("cleanNameForOS(%q, true) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"top/.claude./settings.json", "top/settings.json ", "top/sub./a.txt", "top/a:b", "top/CON", "top/NUL.txt", "top/COM9/a.txt"} {
		if _, ok := zipEntryPathForOS(bad, true); ok {
			t.Errorf("zipEntryPathForOS(%q, true) = ok, want false", bad)
		}
	}

	// 7. Dangling symlinks climbing via ".." across nonexistent components must never collapse lexically and
	// create directories outside $HOME or inside protected dirs; benign/malicious parent symlinks with make_dirs=true
	// and verifyMergeParents symlink guards behave strictly.
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		sshDir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(sshDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, "a-out")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sshDir, filepath.Join(home, "a-ssh")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("nope/../a-out", filepath.Join(home, "climb-out")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("nope/../a-ssh", filepath.Join(home, "climb-ssh")); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			params map[string]any
			absent string
		}{
			{map[string]any{"name": "x.txt", "dest": proto.UploadDestInbox, "dir": "~/climb-out/pwned", "sha256": sha([]byte("x"))}, filepath.Join(outside, "pwned")},
			{map[string]any{"name": "x.txt", "dest": proto.UploadDestInbox, "dir": "~/climb-ssh/pwned", "sha256": sha([]byte("x"))}, filepath.Join(sshDir, "pwned")},
			{map[string]any{"name": "x.txt", "dest": proto.UploadDestPath, "path": "~/climb-out/pwned/x.txt", "make_dirs": true, "sha256": sha([]byte("x"))}, filepath.Join(outside, "pwned")},
			{map[string]any{"name": "x.txt", "dest": proto.UploadDestPath, "path": "~/climb-ssh/pwned/x.txt", "make_dirs": true, "sha256": sha([]byte("x"))}, filepath.Join(sshDir, "pwned")},
		} {
			if _, begin, err := callTransferUpload(t, n, tc.params, []byte("x")); err == nil || begin != nil {
				t.Fatalf("dangling climb symlink %v = %v (begin=%v), want error at begin", tc.params, err, begin)
			}
			notThere(t, tc.absent)
		}

		// Parent symlink under make_dirs=true: benign target succeeds; outside and ~/.config/autostart refuse before MkdirAll.
		realParent := filepath.Join(home, "real-parent")
		if err := os.MkdirAll(realParent, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realParent, filepath.Join(home, "sym-ok")); err != nil {
			t.Fatal(err)
		}
		if _, _, err := callTransferUpload(t, n, map[string]any{
			"name": "ok.txt", "dest": proto.UploadDestPath, "path": "~/sym-ok/work/", "make_dirs": true, "sha256": sha([]byte("ok")),
		}, []byte("ok")); err != nil {
			t.Fatalf("benign parent symlink with make_dirs=true failed: %v", err)
		}
		if got := fileText(t, filepath.Join(realParent, "work", "ok.txt")); got != "ok" {
			t.Fatalf("benign parent symlink content = %q", got)
		}
		if err := os.Symlink(filepath.Join(home, ".config"), filepath.Join(home, "sym-cfg")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".config"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, begin, err := callTransferUpload(t, n, map[string]any{
			"name": "evil.desktop", "dest": proto.UploadDestPath, "path": "~/sym-cfg/autostart/", "make_dirs": true, "sha256": sha([]byte("x")),
		}, []byte("x")); rpcCode(err) != proto.CodeReadOnly || begin != nil {
			t.Fatalf("parent symlink to ~/.config/autostart = %v (begin=%v), want read_only at begin", err, begin)
		}
		notThere(t, filepath.Join(home, ".config", "autostart"))
		if _, begin, err := callTransferUpload(t, n, map[string]any{
			"name": "x.txt", "dest": proto.UploadDestPath, "path": "~/a-out/work/", "make_dirs": true, "sha256": sha([]byte("x")),
		}, []byte("x")); err == nil || begin != nil {
			t.Fatalf("parent symlink to outside = %v (begin=%v), want error at begin", err, begin)
		}
		notThere(t, filepath.Join(outside, "work"))

		// Direct unit test for verifyMergeParents rejecting symlinked target and symlinked intermediate directories.
		mergeTarget := filepath.Join(home, "merge-target")
		if err := os.MkdirAll(mergeTarget, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(mergeTarget, "mid")); err != nil {
			t.Fatal(err)
		}
		if err := verifyMergeParents(mergeTarget, filepath.Join(mergeTarget, "mid", "leaf.txt")); rpcCode(err) != proto.CodeExists {
			t.Fatalf("verifyMergeParents with symlinked intermediate dir = %v, want %s", err, proto.CodeExists)
		}
		symTarget := filepath.Join(home, "sym-target")
		if err := os.Symlink(outside, symTarget); err != nil {
			t.Fatal(err)
		}
		if err := verifyMergeParents(symTarget, filepath.Join(symTarget, "leaf.txt")); rpcCode(err) != proto.CodeExists {
			t.Fatalf("verifyMergeParents with symlinked target = %v, want %s", err, proto.CodeExists)
		}
	}
}
