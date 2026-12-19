package profileexport

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRefuseOverlapAndTraversal(t *testing.T) {
	parent := t.TempDir()
	src := source{home: filepath.Join(parent, "home"), kb: filepath.Join(parent, "kb"), extensions: filepath.Join(parent, "extensions"), memory: filepath.Join(parent, "memory")}
	for _, dir := range []string{src.home, src.kb, src.extensions, src.memory} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		alias := dir + "-alias"
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		for _, output := range []string{dir, filepath.Join(dir, "new"), filepath.Join(alias, "new"), parent, parent + "/home/../escape"} {
			if _, err := destination(src, output); err == nil {
				t.Errorf("accepted overlap or traversal: %q", output)
			}
		}
	}
	for _, name := range []string{"..", "/absolute", "../escape", `..\escape`, "kb/../bad", "a//b", "C:/run"} {
		if validPath(name) {
			t.Errorf("accepted unsafe bundle member %q", name)
		}
	}
}

func TestPublishIsAtomic(t *testing.T) {
	for _, format := range []string{"dir", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			parent := t.TempDir()
			output := filepath.Join(parent, "export")
			failure := errors.New("source failed after first file")
			err := publish(output, format, func(write writeFile) error {
				if err := write("kb/data/note.md", []byte("private")); err != nil {
					return err
				}
				if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("partial output visible")
				}
				return failure
			})
			if !errors.Is(err, failure) {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
				t.Fatal("staging left behind", err)
			}
		})
	}
}

// A source is refused when it or a directory above it is a symbolic link, whether or not the source exists yet.
func TestRefuseALinkAboveASource(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(parent, "real")
	put(t, real, "kb/note.md", "note")
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	plain := source{home: filepath.Join(parent, "home"), kb: filepath.Join(real, "kb"), memory: filepath.Join(real, "missing", "memory"), extensions: filepath.Join(real, "extensions")}
	if err := plain.checkRoots(); err != nil {
		t.Fatalf("refused sources without a link: %v", err)
	}
	for _, linked := range []string{alias, filepath.Join(alias, "kb"), filepath.Join(alias, "missing", "memory")} {
		src := plain
		src.kb = linked
		if err := src.checkRoots(); err == nil || err.Error() != "symbolic link in profile source path" {
			t.Errorf("source %q under a link: %v", linked, err)
		}
	}
}

func TestRefuseLinksAndKeepSafeText(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "home")
	put(t, inside, "extensions/data/other/note.txt", "other installation")
	if err := os.Symlink("other", filepath.Join(inside, "extensions/data/selected")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(inside, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := destination(source{home: inside}, filepath.Join(inside, "outside", "profile")); err == nil {
		t.Error("accepted output under an escaping link")
	}
	out := bundle{write: func(name string, data []byte) error { t.Errorf("leaked %s", name); return nil }}
	err := out.walk(t.Context(), filepath.Join(inside, "extensions"), "data/selected", "extension", func(root fs.FS, name string) error { return out.copy(root, name, "extensions/data/selected/note.txt") })
	if err == nil {
		t.Error("followed linked installation")
	}
	for _, name := range []string{"auth/session.txt", "credentials/account.json", "private_key/value.txt"} {
		put(t, inside, "extensions/data/accounts/"+name, "hidden")
	}
	err = out.walk(t.Context(), filepath.Join(inside, "extensions"), "data/accounts", "extension", func(root fs.FS, name string) error { return out.copy(root, name, "extensions/"+name) })
	if err != nil {
		t.Fatal(err)
	}
}
