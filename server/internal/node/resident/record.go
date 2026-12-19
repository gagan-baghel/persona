package resident

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
)

// RecordStore serializes writes of the node process's hot-upgrade handover
// records and suppresses a write whose bytes equal the last successful write for
// the same key. It is the node-free extraction of the former package-level
// `runnerRecords` table (node root runner_handover.go): the mutex covers the
// stale check, the still-live check and the atomic file write exactly as before,
// so the throttle and dedupe timing is unchanged.
//
// The key is the record identity (conversation id, or the companion key); the
// path is supplied by the caller because path layout stays in the node package.
type RecordStore struct {
	mu      sync.Mutex
	written map[string][]byte
}

// NewRecordStore returns an empty record store.
func NewRecordStore() *RecordStore {
	return &RecordStore{written: map[string][]byte{}}
}

// Write atomically persists data to path unless still returns false when called
// under the store lock, or data is byte-identical to the last successful write
// for key. A failed write does not update the remembered bytes.
func (s *RecordStore) Write(key, path string, data []byte, still func() bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if still != nil && !still() {
		return nil
	}
	if bytes.Equal(s.written[key], data) {
		return nil
	}
	if err := WritePrivateFile(path, data); err != nil {
		return err
	}
	s.written[key] = data
	return nil
}

// Forget drops the remembered bytes for keys without touching disk.
func (s *RecordStore) Forget(keys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.written, key)
	}
}

// Retire drops the remembered bytes for keys and then runs remove while still
// holding the store lock. It preserves the historical critical section that
// deleted the throttle entries and removed the backing files together, so a
// concurrent write cannot interleave between the two.
func (s *RecordStore) Retire(keys []string, remove func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.written, key)
	}
	if remove != nil {
		remove()
	}
}

// Clear drops every remembered byte set. Tests use it to reset the throttle
// without replacing the store.
func (s *RecordStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.written)
}

// WritePrivateFile replaces path atomically with data, readable by this account
// only. It creates the parent directory with 0700 and writes a temp file in the
// same directory before renaming, so a crash never leaves a half-written record.
// Extracted verbatim from the node root package (runner_handover.go).
func WritePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}
