package transcriptindex

import (
	"errors"
	"hash/crc32"
	"io"
	"os"
	"sync"

	"github.com/nwverse/persona/server/internal/transcript/diskindex"
)

const (
	// DefaultMaxBytes bounds the Antigravity checkpoint cache.
	DefaultMaxBytes int64 = 64 << 20
	kind                  = "agy-checkpoint"
	anchorBytes           = 4 << 10
)

// Store is the node's checkpoint cache directory. It is safe for concurrent use.
type Store struct {
	store *diskindex.Store
}

// Open creates or opens the checkpoint cache directory with mode 0700 and an
// LRU byte cap.
func Open(dir string, maxBytes int64) (*Store, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	s, err := diskindex.Open(dir, maxBytes)
	if err != nil {
		return nil, err
	}
	return &Store{store: s}, nil
}

// Dir is the cache directory.
func (s *Store) Dir() string { return s.store.Dir() }

// Save atomically replaces the checkpoint record for key.
func (s *Store) Save(key string, meta diskindex.Meta, payload []byte) error {
	if key == "" {
		return errors.New("transcriptindex: empty key")
	}
	return s.store.PutRecord(kind, key, meta, payload)
}

// Load returns a checksum-validated checkpoint payload and its file identity.
// Corrupt records are removed and reported as a miss.
func (s *Store) Load(key string) ([]byte, diskindex.Meta, bool) {
	if key == "" {
		return nil, diskindex.Meta{}, false
	}
	return s.store.GetRecord(kind, key)
}

// Delete removes a checkpoint record.
func (s *Store) Delete(key string) { s.store.DeleteRecord(kind, key) }

// Stamp computes the identity of the length-byte prefix of rel inside root:
// inode, file size, modification/change times, and a CRC of bounded anchor
// bytes at the start and around length. It opens and closes the source promptly.
func Stamp(root *os.Root, rel string, info os.FileInfo, length int64) (diskindex.Meta, bool) {
	if root == nil || info == nil || !info.Mode().IsRegular() || length < 0 || length > info.Size() {
		return diskindex.Meta{}, false
	}
	f, err := root.Open(rel)
	if err != nil {
		return diskindex.Meta{}, false
	}
	defer f.Close()
	h := crc32.NewIEEE()
	if length > 0 {
		head := min(length, int64(anchorBytes))
		buf := make([]byte, int(head))
		if nr, err := f.ReadAt(buf, 0); err != nil && err != io.EOF || nr != len(buf) {
			return diskindex.Meta{}, false
		}
		_, _ = h.Write(buf)
		tail := min(length, int64(anchorBytes))
		buf = make([]byte, int(tail))
		if nr, err := f.ReadAt(buf, length-tail); err != nil && err != io.EOF || nr != len(buf) {
			return diskindex.Meta{}, false
		}
		_, _ = h.Write(buf)
	}
	meta := diskindex.NewMeta(diskindex.FileInode(info), info.Size(), info.ModTime(), diskindex.FileChangeTime(info), h.Sum32(), []byte{1})
	return meta, true
}

// Validate checks a stored identity against the current source. Exact stat
// matches require mtime and change time equality; a grown file (same inode,
// longer) may have new times, but the sampled anchor bytes of its stored prefix
// must be unchanged.
func Validate(meta diskindex.Meta, root *os.Root, rel string, info os.FileInfo, length int64) bool {
	if root == nil || info == nil || !info.Mode().IsRegular() || length < 0 || length > info.Size() {
		return false
	}
	if tag := meta.Tag(); len(tag) != 1 || tag[0] != 1 {
		return false
	}
	ino := diskindex.FileInode(info)
	if meta.Inode() != 0 && ino != 0 && meta.Inode() != ino {
		return false
	}
	if info.Size() < meta.Size() {
		return false
	}
	if info.Size() == meta.Size() {
		if !meta.ModTime().Equal(info.ModTime()) {
			return false
		}
		ct := diskindex.FileChangeTime(info)
		if !meta.ChangeTime().IsZero() && !ct.IsZero() && !meta.ChangeTime().Equal(ct) {
			return false
		}
	}
	stamp, ok := Stamp(root, rel, info, length)
	return ok && stamp.Sample() == meta.Sample()
}

var defaultStores struct {
	mu     sync.Mutex
	stores map[string]*Store
}

// Default returns the process-wide store at dir with DefaultMaxBytes. The first
// call opens it; later calls share it so concurrent reads reuse one LRU state.
func Default(dir string) (*Store, error) {
	defaultStores.mu.Lock()
	defer defaultStores.mu.Unlock()
	if defaultStores.stores == nil {
		defaultStores.stores = map[string]*Store{}
	}
	if s := defaultStores.stores[dir]; s != nil {
		return s, nil
	}
	s, err := Open(dir, DefaultMaxBytes)
	if err != nil {
		return nil, err
	}
	defaultStores.stores[dir] = s
	return s, nil
}
