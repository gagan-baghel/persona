package resident

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestResidentNewSharesDirectory(t *testing.T) {
	r := New("")
	if r == nil || r.Directory() == nil {
		t.Fatal("New must build a resident with a directory")
	}
	if r.Directory() != r.Directory() {
		t.Fatal("Directory must be the stable process-long instance")
	}
	var nilR *Resident
	if nilR.Directory() == nil {
		t.Fatal("nil Resident accessor must still yield a usable directory")
	}
}

func TestRecordStoreDedupeAndForget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rec.json")
	rs := NewRecordStore()

	// First write persists.
	if err := rs.Write("c1", path, []byte("one"), nil); err != nil {
		t.Fatal(err)
	}
	// The extracted helper writes the same bytes atomically.
	if err := WritePrivateFile(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	// Identical bytes are suppressed by the store (no error).
	if err := rs.Write("c1", path, []byte("one"), nil); err != nil {
		t.Fatal(err)
	}
	// Changed bytes persist.
	if err := rs.Write("c1", path, []byte("two"), nil); err != nil {
		t.Fatal(err)
	}
	// Forget allows the same bytes to be written again.
	rs.Forget("c1")
	if err := rs.Write("c1", path, []byte("two"), nil); err != nil {
		t.Fatal(err)
	}
}

func TestRecordStoreStillFalseSkipsWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rec.json")
	rs := NewRecordStore()
	// still()==false must return nil and must not create the file or remember.
	if err := rs.Write("c", path, []byte("x"), func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("still=false must not write, stat err=%v", err)
	}
}

func TestRecordStoreClearResetsThrottle(t *testing.T) {
	dir := t.TempDir()
	rs := NewRecordStore()
	path := filepath.Join(dir, "a", "rec.json")
	if err := rs.Write("c", path, []byte("x"), nil); err != nil {
		t.Fatal(err)
	}
	rs.Clear()
	if got := rs.written["c"]; got != nil {
		t.Fatal("Clear must drop remembered bytes")
	}
}

func TestRecordStoreConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	rs := NewRecordStore()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 500 {
				key := string(rune('a' + g%26))
				path := filepath.Join(dir, key+".json")
				_ = rs.Write(key, path, []byte{byte(i)}, nil)
			}
		}(g)
	}
	wg.Wait()
}

func TestRecordStoreRetireDropsKeysAndRunsRemove(t *testing.T) {
	rs := NewRecordStore()
	rs.written["c"] = []byte("x")
	rs.written["companion:c"] = []byte("y")
	removed := 0
	rs.Retire([]string{"c", "companion:c"}, func() {
		removed += 1
		// The callback runs under the same lock, so the entries are already gone.
		if len(rs.written) != 0 {
			t.Fatalf("Retire must delete before remove, got %d", len(rs.written))
		}
	})
	if removed != 1 {
		t.Fatalf("remove callback ran %d times, want 1", removed)
	}
	if len(rs.written) != 0 {
		t.Fatalf("Retire must drop all keys, got %d", len(rs.written))
	}
}
