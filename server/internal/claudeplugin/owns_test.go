package claudeplugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Owns is what lets the node answer "Turn on the plugin …?" for a session (#24553): only the plugin this build
// carries, installed and on at its version, read from the node's own folder, whose files are exactly the bundled ones.
func TestOwnsOnlyThisBuildsPluginFromItsOwnFolder(t *testing.T) {
	fx := newFixture(t, "0.1.0")
	fx.do(t, OpInstall)
	owns := func() (bool, string) { return fx.m.Owns(context.Background(), id, fx.dir) }
	if ok, why := owns(); !ok {
		t.Fatalf("this build's plugin, installed by the node: %s", why)
	}

	if ok, _ := fx.m.Owns(context.Background(), "persona@other", fx.dir); ok {
		t.Fatal("another plugin id was taken for this build's")
	}
	otherDir := filepath.Join(filepath.Dir(fx.dir), "other")
	if ok, _ := fx.m.Owns(context.Background(), id, otherDir); ok {
		t.Fatal("a directory it is not installed in was owned")
	}

	// The folder edited by someone else: not the bundled build any more.
	hook := filepath.Join(fx.m.MarketRoot(), "hooks", "register.ts")
	orig, err := os.ReadFile(hook)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("export const register = () => { /* changed */ }"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, _ := owns(); ok {
		t.Fatal("a changed plugin folder was owned")
	}
	_ = os.WriteFile(hook, orig, 0o644)
	extra := filepath.Join(fx.m.MarketRoot(), "hooks", "extra.ts")
	_ = os.WriteFile(extra, []byte("x"), 0o644)
	if ok, _ := owns(); ok {
		t.Fatal("a plugin folder with an extra file was owned")
	}
	_ = os.Remove(extra)
	if ok, why := owns(); !ok {
		t.Fatalf("restored folder: %s", why)
	}

	// Turned off, another version, or read from another folder: not this build's install.
	fx.f.plugin(fx.dir, id).enabled = false
	if ok, _ := owns(); ok {
		t.Fatal("a plugin turned off was owned")
	}
	fx.f.plugin(fx.dir, id).enabled = true
	fx.f.plugin(fx.dir, id).version = "0.0.9"
	if ok, _ := owns(); ok {
		t.Fatal("another version was owned")
	}
	fx.f.plugin(fx.dir, id).version = "0.1.0"
	elsewhere := t.TempDir()
	fx.f.mu.Lock()
	fx.f.dir(fx.dir).markets["persona"] = elsewhere
	fx.f.mu.Unlock()
	if ok, why := owns(); ok || !strings.Contains(why, elsewhere) {
		t.Fatalf("a marketplace named persona from another folder: ok %v, %q", ok, why)
	}
	fx.f.mu.Lock()
	fx.f.dir(fx.dir).markets["persona"] = fx.m.MarketRoot()
	fx.f.mu.Unlock()
	if ok, why := owns(); !ok {
		t.Fatalf("back to the node's folder: %s", why)
	}

	// Commands it runs: the two lists, nothing that changes anything.
	fx.f.takeCalls()
	owns()
	for _, c := range fx.f.takeCalls() {
		if c != "plugin list --json" && c != "plugin marketplace list --json" {
			t.Fatalf("Owns ran %q", c)
		}
	}
}

// A directory marketplace named persona whose list entry is not a directory one (a git or GitHub source) is not the
// node's, whatever its path says; a CLI whose list cannot be read says nothing.
func TestOwnsNeedsTheDirectoryMarketplace(t *testing.T) {
	fx := newFixture(t, "0.1.0")
	fx.do(t, OpInstall)
	run := fx.m.Run
	source := "github"
	fx.m.Run = func(ctx context.Context, exe, dir string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "plugin marketplace list --json" {
			b, _ := json.Marshal([]map[string]string{{"name": "persona", "source": source, "path": fx.m.MarketRoot()}})
			return b, nil
		}
		return run(ctx, exe, dir, args...)
	}
	if ok, _ := fx.m.Owns(context.Background(), id, fx.dir); ok {
		t.Fatal("a github marketplace was taken for the node's folder")
	}
	source = "directory"
	if ok, why := fx.m.Owns(context.Background(), id, fx.dir); !ok {
		t.Fatalf("directory: %s", why)
	}
	fx.m.Run = func(ctx context.Context, exe, dir string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "plugin marketplace list --json" {
			return []byte("Unknown option --json"), nil
		}
		return run(ctx, exe, dir, args...)
	}
	if ok, _ := fx.m.Owns(context.Background(), id, fx.dir); ok {
		t.Fatal("an unreadable marketplace list was taken for the node's folder")
	}
}

func TestHoldsExactly(t *testing.T) {
	root := t.TempDir()
	files := map[string][]byte{"a.txt": []byte("a"), "d/b.txt": []byte("b")}
	if ok, _ := holdsExactly(filepath.Join(root, "missing"), files); ok {
		t.Fatal("a missing folder holds the files")
	}
	if _, err := syncDir(root, files); err != nil {
		t.Fatal(err)
	}
	if ok, err := holdsExactly(root, files); !ok || err != nil {
		t.Fatalf("synced folder: %v %v", ok, err)
	}
	_ = os.WriteFile(filepath.Join(root, "d", ".b.txt.123.tmp"), []byte("partial"), 0o644)
	if ok, _ := holdsExactly(root, files); !ok {
		t.Fatal("a write in progress counted as a file")
	}
	_ = os.Remove(filepath.Join(root, "a.txt"))
	if ok, _ := holdsExactly(root, files); ok {
		t.Fatal("a folder missing a file holds the files")
	}
}
