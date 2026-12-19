package historyadapt

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// ---- backups ----

// Every run starts with a backup beside the data directory, attachments, the search index and lock files left out;
// three are kept, the oldest by name deleted, nothing else touched; a backup that fails starts nothing.
func TestHistoryBackups(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	for p, body := range map[string]string{
		"chats/c/messages/2026-01-01.md":         "- 10:00 a: hello\n",
		"chats/c/attachments/2026-01-01/big.jpg": "jpg",
		".lock":                                  "",
		"history/run.lock":                       "{}",
		"history/plan-x.json":                    "{}",
		"history/media-staging/abc123":           `{"mime":"image/png","data":"cG5n"}`,
		kbwire.SearchIndexDir + "/manifest.json": "{}",
		kbwire.SearchIndexDir + "/seg-1.idx":     "idx",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(data, p)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(data, p), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A hub-mode meeting while it records: its audio is never in a backup; its hub transcript is, as segments.json is.
	meeting := filepath.Join(data, "recordings", "0f8fad5b-d9cb-469f-a165-70867728950e")
	for p, body := range map[string]string{"attachments/audio/0.pcm": "pcm", "attachments/audio/index.json": `{"rate":16000}`, "hub_segments.json": `{"rev":1}`} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(meeting, p)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(meeting, p), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := historyBackupDir(data)
	if err := os.MkdirAll(filepath.Join(dir, "kb-20200101000000.tar.gz"), 0o700); err != nil { // a directory by that name
		t.Fatal(err)
	}
	for _, name := range []string{"notes.txt", "kb-latest.tar.gz", "kb-20200101000001.tar.gz.keep"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	var made []string
	for i := 0; i < 4; i++ {
		p, err := backupKB(data, base.Add(time.Duration(i)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, filepath.Base(p))
		if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", p, info.Mode())
		}
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{"kb-20200101000000.tar.gz", "kb-20200101000001.tar.gz.keep", "kb-20261108110000.tar.gz", "kb-20261108120000.tar.gz",
		"kb-20261108130000.tar.gz", "kb-latest.tar.gz", "notes.txt"}
	if !slices.Equal(names, want) {
		t.Fatalf("left %v (made %v)", names, made)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", info.Mode())
	}
	files := tarNames(t, filepath.Join(dir, made[3]))
	if !slices.Contains(files, "data/chats/c/messages/2026-01-01.md") || !slices.Contains(files, "data/history/plan-x.json") ||
		!slices.Contains(files, "data/recordings/0f8fad5b-d9cb-469f-a165-70867728950e/hub_segments.json") {
		t.Fatalf("archived %v", files)
	}
	for _, f := range files {
		if strings.Contains(f, "attachments") || strings.Contains(f, ".pcm") || strings.HasSuffix(f, ".lock") ||
			strings.Contains(f, "/"+kbwire.SearchIndexDir) || strings.Contains(f, "media-staging") {
			t.Fatalf("archived %s", f)
		}
	}

}

// tarNames are the entries of a .tar.gz.
func tarNames(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, h.Name)
	}
}

// A data directory that is a link is backed up where it leads; a backup that would keep no file fails.
func TestHistoryBackupFollowsALinkedDataDir(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "chats", "c", "messages"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "chats", "c", "messages", "2026-01-01.md"), []byte("- 10:00 a: hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "data")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	p, err := backupKB(link, time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if files := tarNames(t, p); !slices.Contains(files, "data/chats/c/messages/2026-01-01.md") {
		t.Fatalf("archived %v", files)
	}
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := backupKB(empty, time.Now()); err == nil {
		t.Fatal("an empty backup counted")
	}
	entries, _ := os.ReadDir(historyBackupDir(empty))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".kb-") {
			t.Fatalf("left %s", e.Name())
		}
	}
}
