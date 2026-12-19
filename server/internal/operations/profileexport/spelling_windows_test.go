package profileexport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// On Windows one directory has several spellings: its 8.3 short name and any letter case. None of them is a link,
// and the overlap and containment checks see through all of them (#32586).
func TestWindowsSpellingsOfASource(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "persona home")
	src := source{home: home, kb: filepath.Join(parent, "knowledge base"), memory: filepath.Join(parent, "claude memory"), extensions: filepath.Join(parent, "extension data")}
	for _, dir := range []string{home, src.kb, src.memory, src.extensions} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	spellings := map[string]func(string) string{"upper case": strings.ToUpper}
	if shortName(t, src.kb) != src.kb {
		spellings["8.3"] = func(p string) string { return shortName(t, p) }
	} else {
		t.Log("this volume makes no 8.3 names: only letter case is checked")
	}
	for kind, spell := range spellings {
		spelled := source{home: home, kb: spell(src.kb), memory: spell(src.memory), extensions: spell(src.extensions)}
		if err := spelled.checkRoots(); err != nil {
			t.Errorf("%s: refused sources without a link: %v", kind, err)
		}
		for _, root := range []string{src.kb, src.memory, src.extensions} {
			if _, err := destination(spelled, filepath.Join(root, "export")); err == nil || err.Error() != "output overlaps a profile source" {
				t.Errorf("%s: output inside %s: %v", kind, filepath.Base(root), err)
			}
		}
		around := spelled
		around.kb = spell(parent)
		if err := around.checkRoots(); err == nil || err.Error() != "invalid profile source directory" {
			t.Errorf("%s: a source that holds the runtime: %v", kind, err)
		}
	}

	// Another manager's knowledge base, named by a spelling the resolved home does not share, is still that manager's.
	other := filepath.Join(home, "managers", "m-other", "data")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	for kind, spell := range spellings {
		config, err := json.Marshal(map[string]string{"id": "m-side", "database_url": "postgres://localhost/side", "kb_dir": spell(other)})
		if err != nil {
			t.Fatal(err)
		}
		put(t, home, "managers/m-side/manager.json", string(config))
		if _, err := discover(home, options{managerID: "m-side"}); err == nil || err.Error() != "knowledge path belongs to another manager" {
			t.Errorf("%s: knowledge base of another manager: %v", kind, err)
		}
	}
}

// shortName is p with each name that has an 8.3 alias written as that alias; p itself where the volume makes none.
func shortName(t *testing.T, p string) string {
	t.Helper()
	long, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_PATH)
	for {
		n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
		if err != nil {
			t.Fatal(err)
		}
		if n <= uint32(len(buf)) {
			return syscall.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n)
	}
}
