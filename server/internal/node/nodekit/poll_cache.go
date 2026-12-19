package nodekit

import (
	"container/list"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// PollExistsMax bounds cached path presence / settled archive stat entries across polling passes.
	PollExistsMax = 32768

	// PollDirNamesMax bounds cached settled directory name listings across polling passes.
	PollDirNamesMax = 1024

	// PollExistsMaxAge periodically rechecks cached entries even when directory stamps match.
	PollExistsMaxAge = 60 * time.Second

	// PollExistsSettle requires directory/file timestamps to have settled before caching.
	PollExistsSettle = 2 * time.Second

	// PollExistsOn enables stamp-validated poll caches on Unix filesystems with directory ctime.
	PollExistsOn = runtime.GOOS == "darwin" || runtime.GOOS == "linux"
)

type pollLRU[K comparable, V any] struct {
	max   int
	items map[K]*list.Element
	order list.List
}

type pollLRUItem[K comparable, V any] struct {
	key K
	val V
}

func newPollLRU[K comparable, V any](max int) *pollLRU[K, V] {
	return &pollLRU[K, V]{max: max, items: map[K]*list.Element{}}
}

func (c *pollLRU[K, V]) get(k K) (V, bool) {
	el, ok := c.items[k]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*pollLRUItem[K, V]).val, true
}

func (c *pollLRU[K, V]) put(k K, v V) {
	if el, ok := c.items[k]; ok {
		el.Value.(*pollLRUItem[K, V]).val = v
		c.order.MoveToFront(el)
		return
	}
	c.items[k] = c.order.PushFront(&pollLRUItem[K, V]{key: k, val: v})
	for c.max > 0 && c.order.Len() > c.max {
		el := c.order.Back()
		c.order.Remove(el)
		delete(c.items, el.Value.(*pollLRUItem[K, V]).key)
	}
}

func (c *pollLRU[K, V]) len() int { return c.order.Len() }

// CleanAbsolutePollPath reports whether path is an already-clean absolute path whose parent can be split safely.
func CleanAbsolutePollPath(path string) bool {
	if runtime.GOOS == "windows" {
		return filepath.IsAbs(path) && filepath.Clean(path) == path
	}
	return IsCleanUnixAbsPath(path)
}

// IsCleanUnixAbsPath reports whether path is an absolute Unix path equal to filepath.Clean(path) without allocating.
func IsCleanUnixAbsPath(path string) bool {
	n := len(path)
	if n == 0 || path[0] != '/' {
		return false
	}
	if n == 1 {
		return true
	}
	if path[n-1] == '/' {
		return false
	}
	for i := 1; i < n; {
		j := strings.IndexByte(path[i:], '/')
		var seg string
		if j < 0 {
			seg = path[i:]
			i = n
		} else {
			seg = path[i : i+j]
			i += j + 1
		}
		if len(seg) == 0 || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// PollParentDir returns the parent directory of a path already verified by CleanAbsolutePollPath without calling filepath.Clean.
func PollParentDir(path string) string {
	if runtime.GOOS == "windows" {
		return filepath.Dir(path)
	}
	i := strings.LastIndexByte(path, '/')
	if i <= 0 {
		return "/"
	}
	return path[:i]
}

// SettledFileInfo reports whether info has a valid ctime and both mtime and ctime have settled past PollExistsSettle.
func SettledFileInfo(info os.FileInfo, at time.Time) bool {
	if info == nil {
		return false
	}
	changed := FileChangeTime(info)
	return !changed.IsZero() && at.Sub(changed) > PollExistsSettle &&
		at.Sub(info.ModTime()) > PollExistsSettle
}

// SamePollDir reports whether cached and current refer to the same directory with matching mtime/ctime within PollExistsMaxAge.
func SamePollDir(cached, current os.FileInfo, checkedAt, at time.Time) bool {
	age := at.Sub(checkedAt)
	return age >= 0 && age < PollExistsMaxAge && os.SameFile(cached, current) &&
		cached.ModTime().Equal(current.ModTime()) && FileChangeTime(cached).Equal(FileChangeTime(current))
}

// ReadDirNames enumerates an already stat'ed directory in sorted order, the same way filepath.Glob does.
func ReadDirNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	slices.Sort(names)
	return names, err
}

type pollExistsEntry struct {
	dir       os.FileInfo
	exists    bool
	info      os.FileInfo // non-nil only for settled, non-symlink regular files when exists is true
	checkedAt time.Time
}

// PollExistsCache caches path existence and settled regular-file FileInfo across polling passes.
type PollExistsCache struct {
	mu      sync.Mutex
	entries *pollLRU[string, pollExistsEntry]
}

func (c *PollExistsCache) lookup(path string, dir os.FileInfo, at time.Time) (pollExistsEntry, bool) {
	c.mu.Lock()
	var entry pollExistsEntry
	var hit bool
	if c.entries != nil {
		entry, hit = c.entries.get(path)
	}
	c.mu.Unlock()
	if hit && SamePollDir(entry.dir, dir, entry.checkedAt, at) {
		return entry, true
	}
	return pollExistsEntry{}, false
}

// Put records a path lookup validated by dir at time at.
func (c *PollExistsCache) Put(path string, dir os.FileInfo, exists bool, info os.FileInfo, at time.Time) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = newPollLRU[string, pollExistsEntry](PollExistsMax)
	}
	c.entries.put(path, pollExistsEntry{dir: dir, exists: exists, info: info, checkedAt: at})
	c.mu.Unlock()
}

// Len returns the number of entries currently stored in the cache.
func (c *PollExistsCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return 0
	}
	return c.entries.len()
}

// PathPresence checks path existence/directory status using dir as the settled parent directory stamp.
func (c *PollExistsCache) PathPresence(path string, dir os.FileInfo, at time.Time, lstat, stat func(string) (os.FileInfo, error), onStat func(os.FileInfo)) (bool, error) {
	if entry, hit := c.lookup(path, dir, at); hit {
		if entry.exists {
			return false, nil
		}
		return false, os.ErrNotExist
	}
	info, err := lstat(path)
	var cachedInfo os.FileInfo
	switch {
	case err == nil && info.Mode()&os.ModeSymlink == 0:
		if onStat != nil {
			onStat(info)
		}
		if info.IsDir() {
			return true, nil
		}
		if info.Mode().IsRegular() && SettledFileInfo(info, at) {
			cachedInfo = info
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		info, err := stat(path)
		return err == nil && info.IsDir(), err
	}
	c.Put(path, dir, err == nil, cachedInfo, at)
	return false, err
}

// ArchiveStat returns FileInfo for an immutable archive path using dir as the settled parent directory stamp.
func (c *PollExistsCache) ArchiveStat(path string, dir os.FileInfo, at time.Time, lstat, stat func(string) (os.FileInfo, error)) (os.FileInfo, error) {
	if entry, hit := c.lookup(path, dir, at); hit {
		if !entry.exists {
			return nil, os.ErrNotExist
		}
		if entry.info != nil {
			return entry.info, nil
		}
	}
	info, err := lstat(path)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink == 0:
		if !info.IsDir() {
			var cachedInfo os.FileInfo
			if info.Mode().IsRegular() && SettledFileInfo(info, at) {
				cachedInfo = info
			}
			c.Put(path, dir, true, cachedInfo, at)
		}
		return info, nil
	case errors.Is(err, os.ErrNotExist):
		c.Put(path, dir, false, nil, at)
		return nil, os.ErrNotExist
	}
	return stat(path)
}

type pollDirNamesEntry struct {
	dir       os.FileInfo
	names     []string
	checkedAt time.Time
}

// PollDirNamesCache caches sorted directory entry names validated by the directory's settled stamp.
type PollDirNamesCache struct {
	mu      sync.Mutex
	entries *pollLRU[string, pollDirNamesEntry]
}

// Lookup returns cached sorted names when dir's stamp still matches within PollExistsMaxAge.
func (c *PollDirNamesCache) Lookup(dir string, info os.FileInfo, at time.Time) ([]string, bool) {
	c.mu.Lock()
	var entry pollDirNamesEntry
	var hit bool
	if c.entries != nil {
		entry, hit = c.entries.get(dir)
	}
	c.mu.Unlock()
	if hit && SamePollDir(entry.dir, info, entry.checkedAt, at) {
		return entry.names, true
	}
	return nil, false
}

// Put records sorted names for dir validated by info at time at.
func (c *PollDirNamesCache) Put(dir string, info os.FileInfo, names []string, at time.Time) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = newPollLRU[string, pollDirNamesEntry](PollDirNamesMax)
	}
	c.entries.put(dir, pollDirNamesEntry{dir: info, names: names, checkedAt: at})
	c.mu.Unlock()
}

// Len returns the number of cached directories.
func (c *PollDirNamesCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return 0
	}
	return c.entries.len()
}

// DirNames lists sorted directory entry names using c when c is non-nil and dir is clean and settled.
func (c *PollDirNamesCache) DirNames(dir string, at time.Time, stat func(string) (os.FileInfo, error), read func(string) ([]string, error)) ([]string, error) {
	info, err := stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, &os.PathError{Op: "readdir", Path: dir, Err: syscall.ENOTDIR}
	}
	if c == nil || !CleanAbsolutePollPath(dir) || !SettledFileInfo(info, at) {
		return read(dir)
	}
	if names, hit := c.Lookup(dir, info, at); hit {
		return names, nil
	}
	names, err := read(dir)
	if err != nil {
		return names, err
	}
	c.Put(dir, info, names, at)
	return names, nil
}

type staleZstDir struct {
	dir       os.FileInfo
	checkedAt time.Time
	stale     map[string]bool
}

// StaleZstDirCache remembers settled compressed (.jsonl.zst) rollout archives outside the recent activity window
// per parent directory so periodic rescans stat each unchanged settled older directory once instead of re-statting
// thousands of immutable archive files. Uncompressed .jsonl files, symlinks, and unsettled entries are never cached.
// Callers serialize access under their own lock.
type StaleZstDirCache struct {
	dirs map[string]*staleZstDir
}

// Prune drops cached directories not present in keep.
func (c *StaleZstDirCache) Prune(keep map[string]bool) {
	for dir := range c.dirs {
		if !keep[dir] {
			delete(c.dirs, dir)
		}
	}
}

// Len returns the number of directories currently tracked.
func (c *StaleZstDirCache) Len() int { return len(c.dirs) }

type staleZstDirCheck struct {
	info      os.FileInfo
	settled   bool
	unchanged bool
}

// StaleZstPass holds per-scan directory validation state for StaleZstDirCache.
type StaleZstPass struct {
	cache   *StaleZstDirCache
	now     time.Time
	window  time.Duration
	stat    func(string) (os.FileInfo, error)
	lstat   func(string) (os.FileInfo, error)
	checked map[string]staleZstDirCheck
}

// NewPass begins one scan pass over older rollouts at time now with activity cutoff window.
func (c *StaleZstDirCache) NewPass(now time.Time, window time.Duration) *StaleZstPass {
	return &StaleZstPass{
		cache:  c,
		now:    now,
		window: window,
		stat:   os.Stat,
		lstat:  os.Lstat,
	}
}

func (p *StaleZstPass) checkDir(dir string) staleZstDirCheck {
	if dc, ok := p.checked[dir]; ok {
		return dc
	}
	if p.checked == nil {
		p.checked = make(map[string]staleZstDirCheck)
	}
	info, err := p.stat(dir)
	if err != nil || !info.IsDir() {
		delete(p.cache.dirs, dir)
		p.checked[dir] = staleZstDirCheck{}
		return staleZstDirCheck{}
	}
	settled := SettledFileInfo(info, p.now)
	unchanged := false
	if settled {
		if prev := p.cache.dirs[dir]; prev != nil && SamePollDir(prev.dir, info, prev.checkedAt, p.now) {
			unchanged = true
		} else if p.cache.dirs != nil {
			delete(p.cache.dirs, dir)
		}
	} else if p.cache.dirs != nil {
		delete(p.cache.dirs, dir)
	}
	dc := staleZstDirCheck{info: info, settled: settled, unchanged: unchanged}
	p.checked[dir] = dc
	return dc
}

// Skip reports whether path is a known settled .jsonl.zst archive outside the activity window in an unchanged directory.
func (p *StaleZstPass) Skip(path string) bool {
	if !PollExistsOn || !strings.HasSuffix(path, ".jsonl.zst") || !CleanAbsolutePollPath(path) {
		return false
	}
	dir := PollParentDir(path)
	if dc := p.checkDir(dir); dc.unchanged {
		return p.cache.dirs[dir].stale[path]
	}
	return false
}

// Record caches path as a stale compressed archive when it is a settled non-symlink regular file older than window
// inside a settled parent directory.
func (p *StaleZstPass) Record(path string) {
	if !PollExistsOn || !strings.HasSuffix(path, ".jsonl.zst") || !CleanAbsolutePollPath(path) {
		return
	}
	dir := PollParentDir(path)
	dc := p.checkDir(dir)
	if !dc.settled {
		return
	}
	lst, err := p.lstat(path)
	if err != nil || !lst.Mode().IsRegular() || p.now.Sub(lst.ModTime()) <= p.window || !SettledFileInfo(lst, p.now) {
		return
	}
	if p.cache.dirs == nil {
		p.cache.dirs = map[string]*staleZstDir{}
	}
	entry := p.cache.dirs[dir]
	if entry == nil {
		entry = &staleZstDir{dir: dc.info, checkedAt: p.now, stale: map[string]bool{}}
		p.cache.dirs[dir] = entry
	}
	entry.stale[path] = true
}
