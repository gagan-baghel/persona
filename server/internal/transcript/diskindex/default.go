package diskindex

import (
	"path/filepath"
	"sync"
)

// syncMutex is a tiny alias so platform files share one mutex type.
type syncMutex = sync.Mutex

var defaults struct {
	mu       sync.Mutex
	root     string
	maxBytes int64
	stores   map[string]*Store
}

// ConfigureRoot points the process's default index store at dir (an existing
// or new user-private folder) with an LRU cap. It returns a function restoring
// the previous configuration; tests use it to isolate their cache.
func ConfigureRoot(dir string, maxBytes int64) func() {
	defaults.mu.Lock()
	oldRoot, oldMax, oldStores := defaults.root, defaults.maxBytes, defaults.stores
	defaults.root, defaults.maxBytes, defaults.stores = dir, maxBytes, map[string]*Store{}
	defaults.mu.Unlock()
	return func() {
		defaults.mu.Lock()
		defaults.root, defaults.maxBytes, defaults.stores = oldRoot, oldMax, oldStores
		defaults.mu.Unlock()
	}
}

// DefaultRoot is the user-private transcript-index folder
// (<user cache>/persona/transcript-index, 0700) or the configured override.
func DefaultRoot() (string, error) {
	defaults.mu.Lock()
	root := defaults.root
	defaults.mu.Unlock()
	if root != "" {
		if err := ensurePrivateDir(root); err != nil {
			return "", err
		}
		return root, nil
	}
	return defaultRoot()
}

// DefaultStore returns the process-wide store for subname under the
// transcript-index folder.
func DefaultStore(subname string, maxBytes int64) (*Store, error) {
	root, err := DefaultRoot()
	if err != nil {
		return nil, err
	}
	defaults.mu.Lock()
	defer defaults.mu.Unlock()
	if maxBytes <= 0 {
		maxBytes = defaults.maxBytes
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if defaults.stores == nil {
		defaults.stores = map[string]*Store{}
	}
	key := subname + "|" + itoa(maxBytes)
	if s, ok := defaults.stores[key]; ok {
		return s, nil
	}
	s, err := Open(filepath.Join(root, subname), maxBytes)
	if err != nil {
		return nil, err
	}
	defaults.stores[key] = s
	return s, nil
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
