package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseTrustSettingValue(t *testing.T) {
	machine, dir, access, err := ParseTrustSettingValue(json.RawMessage(`{"machine":" retired-node ","directory":" /srv/work/app/ "}`))
	if err != nil || machine != "retired-node" || dir != "/srv/work/app/" || access != "edit" {
		t.Fatalf("default edit parse = (%q, %q, %q, %v)", machine, dir, access, err)
	}
	machine, dir, access, err = ParseTrustSettingValue(json.RawMessage(`{"machine":"box","directory":"~/repo","access":"read"}`))
	if err != nil || machine != "box" || dir != "~/repo" || access != "read" {
		t.Fatalf("read parse = (%q, %q, %q, %v)", machine, dir, access, err)
	}
	for _, raw := range []string{`"box"`, `{"machine":"box","directory":"/srv/app","access":"write"}`} {
		if _, _, _, err := ParseTrustSettingValue(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
}

func TestNormalizeOfflineTrustDir(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"/srv/work/app/", "/srv/work/app"},
		{"/srv//work/./app/../app/", "/srv/work/app"},
		{"/", "/"},
		{"~", "~"},
		{"~/work//repo/", "~/work/repo"},
		{"~/../escape", ""},
		{"relative/path", ""},
		{"", ""},
		{`C:\Projects\app\`, `C:\Projects\app`},
		{"c:/Projects/app/", `C:\Projects\app`},
		{`C:relative`, ""},
		{`\\server\share\app`, ""},
	} {
		if got := NormalizeOfflineTrustDir(tc.in); got != tc.want {
			t.Errorf("NormalizeOfflineTrustDir(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveStoredTrustMachine(t *testing.T) {
	have := map[string]bool{
		"retired-node|/srv/work/app|edit": true,
		"Old-Mac|/opt/repos/tool|read":    true,
		"dup|/srv/a|edit":                 true,
		"Dup|/srv/b|edit":                 true,
	}
	if id, ok, err := ResolveStoredTrustMachine(have, "retired-node"); err != nil || !ok || id != "retired-node" {
		t.Fatalf("exact match = (%q, %v, %v)", id, ok, err)
	}
	if id, ok, err := ResolveStoredTrustMachine(have, "old-mac"); err != nil || !ok || id != "Old-Mac" {
		t.Fatalf("case-insensitive match = (%q, %v, %v)", id, ok, err)
	}
	if id, ok, err := ResolveStoredTrustMachine(have, "dup"); err != nil || !ok || id != "dup" {
		t.Fatalf("exact beats ambiguous = (%q, %v, %v)", id, ok, err)
	}
	if _, _, err := ResolveStoredTrustMachine(have, "DUP"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity error, got %v", err)
	}
	if _, ok, err := ResolveStoredTrustMachine(have, "missing"); err != nil || ok {
		t.Fatalf("missing = (%v, %v)", ok, err)
	}
	if _, ok, err := ResolveStoredTrustMachine(have, "   "); err != nil || ok {
		t.Fatalf("blank = (%v, %v)", ok, err)
	}
}

func TestMatchOfflineTrustRemoveBoundaries(t *testing.T) {
	have := map[string]bool{
		"retired-node|/srv/work/app|edit":     true,
		"retired-node|/srv/work/app/sub|edit": true,
		"retired-node|/srv/work/app|read":     true,
		"retired-node|~/docs/notes|edit":      true,
		`win-old|C:\Projects\App|edit`:        true,
	}

	// Exact POSIX match (with trailing slash cleaning) only matches the exact directory and access.
	target, dir, match, err := MatchOfflineTrustRemove(have, "RETIRED-NODE", "/srv/work/app/", "edit", "box, server")
	if err != nil || target != "retired-node" || dir != "/srv/work/app" {
		t.Fatalf("offline exact remove = (%q, %q, %v)", target, dir, err)
	}
	if !match("retired-node|/srv/work/app|edit") || match("retired-node|/srv/work/app/sub|edit") || match("retired-node|/srv/work/app|read") {
		t.Fatal("matcher matched sibling, child, or wrong access")
	}

	// Offline ~/... match without known Home.
	target, dir, match, err = MatchOfflineTrustRemove(have, "retired-node", "~/docs//notes/", "edit", "box, server")
	if err != nil || target != "retired-node" || dir != "~/docs/notes" || !match("retired-node|~/docs/notes|edit") {
		t.Fatalf("offline tilde remove = (%q, %q, %v)", target, dir, err)
	}

	// Offline Windows drive match with different slash/casing.
	target, dir, match, err = MatchOfflineTrustRemove(have, "win-old", "c:/projects/app/", "edit", "box, server")
	if err != nil || target != "win-old" || !match(`win-old|C:\Projects\App|edit`) {
		t.Fatalf("offline windows remove = (%q, %q, %v)", target, dir, err)
	}

	// Non-existent machine, directory, or access returns clear errors.
	if _, _, _, err := MatchOfflineTrustRemove(have, "never-existed", "/srv/work/app", "edit", "box, server"); err == nil || !strings.Contains(err.Error(), "unknown machine") {
		t.Fatalf("expected unknown machine error, got %v", err)
	}
	if _, _, _, err := MatchOfflineTrustRemove(have, "retired-node", "/srv/work/missing", "edit", "box, server"); err == nil || !strings.Contains(err.Error(), "no remembered edit entry") {
		t.Fatalf("expected missing directory error, got %v", err)
	}
	if _, _, _, err := MatchOfflineTrustRemove(have, "retired-node", "/srv/work", "edit", "box, server"); err == nil {
		t.Fatal("parent directory must not match child entry")
	}
	if _, _, _, err := MatchOfflineTrustRemove(have, "retired-node", "~/docs/notes", "read", "box, server"); err == nil || !strings.Contains(err.Error(), "no remembered read entry") {
		t.Fatalf("expected wrong access error, got %v", err)
	}
	if _, _, _, err := MatchOfflineTrustRemove(have, "retired-node", "relative/dir", "edit", "box, server"); err == nil || !strings.Contains(err.Error(), "must be an absolute path") {
		t.Fatalf("expected invalid directory error, got %v", err)
	}
}

// A remembered kind covers its directory's tree on its machine with its access, however the directory is spelled
// (#8095); a too-broad directory covers only itself, and nothing covers a sibling whose name only starts the same.
func TestTrustCoversTreeSpellingsAndBreadth(t *testing.T) {
	homes := map[string]TrustHome{
		"box": NewTrustHome("/home/me", "/data/home/me"),
		"mac": NewTrustHome("/Users/me", ""),
		"win": NewTrustHome(`C:\Users\me`, `D:\Profiles\me`),
	}
	have := map[string]bool{
		"box|/home/me/src/tool|edit":     true,
		"box|/home/me|edit":              true, // remembered on a card before #8095: the home itself, exact only
		"box|/srv|edit":                  true, // right under /: exact only
		"box|/data/home/me/notes/|edit":  true, // an older key in the resolved spelling, with a trailing slash
		"mac|~/work|read":                true,
		`box|\\server\share\app|edit`:    true, // UNC paths match only as written
		`win|C:\Users\me|edit`:           true, // the Windows home itself: exact only (case- and slash-insensitive)
		`win|C:\Users|edit`:              true, // right under drive root: exact only
		`win|c:/Users/Me/src/tool/|edit`: true, // legacy Windows key with forward slashes and mixed case
		`win|D:\Profiles\me\notes|edit`:  true, // legacy Windows key in HomeReal spelling
		"win|~/docs|read":                true,
	}
	for _, tc := range []struct {
		key  string
		want bool
	}{
		{"box|/home/me/src/tool|edit", true},
		{"box|/home/me/src/tool/cli|edit", true},
		{"box|/home/me/src/tool/cli/deep/er|edit", true},
		{"box|/home/me//src/tool/|edit", true},
		{"box|/home/me/src/./tool/../tool/cli|edit", true},
		{"box|/data/home/me/src/tool|edit", true},
		{"box|/data/home/me/src/tool/cli|edit", true},
		{"box|~/src/tool/cli|edit", true},
		{"box|/home/me/notes/today|edit", true},
		{"box|/home/me/src/toolbox|edit", false},
		{"box|/home/me/src/other|edit", false},
		{"box|/home/me/src|edit", false},
		{"box|/home/me|edit", true},
		{"box|/data/home/me|edit", true},
		{"box|/home/me/anything|edit", false},
		{"box|/srv|edit", true},
		{"box|/srv/app|edit", false},
		{"box|/home/me/src/tool/cli|read", false},
		{"other|/home/me/src/tool/cli|edit", false},
		{"mac|/Users/me/work/app|read", true},
		{"mac|/Users/me/work/app|edit", false},
		{`box|\\server\share\app|edit`, true},
		{`box|\\server\share\app\x|edit`, false},
		{`win|C:\Users\me|edit`, true},
		{`win|c:/users/ME/|edit`, true},
		{`win|D:\Profiles\me|edit`, true},
		{`win|C:\Users\me\x|edit`, false},
		{`win|C:\Users|edit`, true},
		{`win|c:/users/|edit`, true},
		{`win|C:\Users\other|edit`, false},
		{`win|C:\Users\me\src\tool|edit`, true},
		{`win|C:\Users\ME\src\tool\cli|edit`, true},
		{`win|c:/users/me/src/./tool/../tool/cli/|edit`, true},
		{`win|D:\Profiles\me\src\tool\cli|edit`, true},
		{`win|~/src/tool/cli|edit`, true},
		{`win|C:\Users\me\src\toolbox|edit`, false},
		{`win|C:\Users\me\notes\today|edit`, true},
		{`win|C:\Users\me\docs\spec|read`, true},
		{`win|C:\Users\me\docs\spec|edit`, false},
	} {
		if got := TrustCovers(have, homes, tc.key); got != tc.want {
			t.Errorf("TrustCovers(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
	// No home reported (an older hub's list, an offline machine never seen): only the lexical forms meet.
	if !TrustCovers(have, nil, "box|/home/me/src/tool/cli|edit") || TrustCovers(have, nil, "box|/data/home/me/src/tool|edit") {
		t.Error("without homes: the tree should match lexically and the resolved spelling should not")
	}
	for dir, want := range map[string]bool{"/": false, "/home": false, "/home/me": false, "/data/home/me": false,
		"/home/me/src": true, "/opt/repo": true, "/home/me/*": false} {
		if got := TrustTreeDir(TrustDir(dir, homes["box"]), homes["box"]); got != want {
			t.Errorf("TrustTreeDir(%q) = %v, want %v", dir, got, want)
		}
	}
	for dir, want := range map[string]bool{
		`C:\`: false, "C:/": false, `C:\Users`: false, "c:/Program Files": false,
		`C:\Users\me`: false, "c:/users/ME/": false, `D:\Profiles\me`: false, "d:/profiles/ME": false,
		"~": false, "~/..": false, `\\server\share\work`: false, `C:work`: false, `\work`: false,
		`C:\Users\me\*`: false, `C:\Users\me\src`: true, "c:/Projects/app": true, "~/src": true,
	} {
		if got := TrustTreeDir(TrustDir(dir, homes["win"]), homes["win"]); got != want {
			t.Errorf("win TrustTreeDir(%q) = %v, want %v", dir, got, want)
		}
	}
}
