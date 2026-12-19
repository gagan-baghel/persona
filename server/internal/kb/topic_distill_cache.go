package kb

// The topics scan caches persisted marks, hashes of trimmed chat summaries and project timeline line counts (#26351).
// Each lookup checks the path because another Store, process or hand edit can change or replace a file. Entries
// keep derived values and their file stamps, and a scan drops entries whose sources have disappeared.

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
)

// distillSourceKey identifies one source across scans. A project and a chat can have the same ID.
type distillSourceKey struct{ kind, id string }

// distillFileStamp adds the file mode to the size, mtime and inode used by metaCache. A chmod can make an
// otherwise unchanged file unreadable, so it must invalidate the value read under the old permissions.
type distillFileStamp struct {
	version metaStamp
	mode    os.FileMode
}

// distillStamp records the file identity, version and mode from one stat.
func distillStamp(info os.FileInfo) distillFileStamp {
	return distillFileStamp{stampOf(info), info.Mode()}
}

// distillFileValue ties a derived value to the version of the open file it was read from.
type distillFileValue[T any] struct {
	stamp distillFileStamp
	value T
}

// distillFileCache holds one value per source. Its mutex is a leaf lock.
type distillFileCache[T any] struct {
	mu         sync.Mutex
	entries    map[distillSourceKey]distillFileValue[T]
	reads      uint64            // file reads observed by tests
	beforeOpen func(path string) // test hook between the path stat and open in fill
}

// read holds mu from the path stat through any refill, so a lookup and a write-through cannot race to publish an
// entry. The decoder receives the read error so callers can preserve their existing treatment of partial reads.
func (c *distillFileCache[T]) read(key distillSourceKey, path string, decode func([]byte, error) T) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		delete(c.entries, key)
		var zero T
		return zero
	}
	if err == nil {
		if value, ok := c.match(key, info); ok {
			return value
		}
	}
	return c.fill(key, path, decode)
}

// match returns the saved value if the path still names the version read. The caller holds mu.
func (c *distillFileCache[T]) match(key distillSourceKey, info os.FileInfo) (T, bool) {
	saved, ok := c.entries[key]
	return saved.value, ok && info.Mode().IsRegular() && saved.stamp == distillStamp(info)
}

// fill reads through one handle so a replacement between the path stat and open cannot pair a value with the
// wrong stamp. The caller holds mu.
func (c *distillFileCache[T]) fill(key distillSourceKey, path string, decode func([]byte, error) T) T {
	delete(c.entries, key)
	c.reads++
	if c.beforeOpen != nil {
		c.beforeOpen(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return decode(nil, err)
	}
	defer f.Close()
	before, statErr := f.Stat()
	raw, err := io.ReadAll(f)
	value := decode(raw, err)
	if err == nil && statErr == nil && int64(len(raw)) == before.Size() {
		c.remember(key, f, before, value)
	}
	return value
}

// remember keeps a complete read only if the regular file has the same stamp before and after it. The caller holds mu.
func (c *distillFileCache[T]) remember(key distillSourceKey, f *os.File, before os.FileInfo, value T) {
	if !before.Mode().IsRegular() {
		return
	}
	stamp := distillStamp(before)
	if after, err := f.Stat(); err != nil || distillStamp(after) != stamp {
		return
	}
	if c.entries == nil {
		c.entries = make(map[distillSourceKey]distillFileValue[T])
	}
	c.entries[key] = distillFileValue[T]{stamp, value}
}

// discard drops an entry after the scan can no longer stat its path.
func (c *distillFileCache[T]) discard(key distillSourceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// prune drops entries for sources that disappeared from the listing and will no longer look up their paths.
func (c *distillFileCache[T]) prune(seen map[distillSourceKey]struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if _, ok := seen[key]; !ok {
			delete(c.entries, key)
		}
	}
}

// pruneDistillFiles uses the scan's source listings to bound all three caches.
func (s *Store) pruneDistillFiles(projects []*Project, chats []*Chat) {
	seen := make(map[distillSourceKey]struct{}, len(projects)+len(chats))
	for _, p := range projects {
		seen[distillSourceKey{KindProject, p.Slug}] = struct{}{}
	}
	for _, c := range chats {
		seen[distillSourceKey{KindChat, c.ID}] = struct{}{}
	}
	s.topicMarks.prune(seen)
	s.distillHashes.prune(seen)
	s.distillLogCounts.prune(seen)
}

// topicMark reads a source's persisted progress, with a zero mark for a missing file.
func (s *Store) topicMark(kind, id string) topicMark {
	return s.topicMarks.read(distillSourceKey{kind, id}, s.path(kind, id, topicMarkFile), decodeTopicMark)
}

// putTopicMark writes progress and reads it back under the cache lock. The value then comes from the stamped file
// even if another writer replaced it, and matches disk decoding (for example, At loses its monotonic clock reading).
// The caller holds topicMu and then takes the leaf cache lock here.
func (s *Store) putTopicMark(kind, id string, m topicMark) error {
	path := s.path(kind, id, topicMarkFile)
	c := &s.topicMarks
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := writeJSON(path, m); err != nil {
		return err
	}
	c.fill(distillSourceKey{kind, id}, path, decodeTopicMark)
	return nil
}

// decodeTopicMark preserves readJSON's zero value on I/O errors and any fields that Unmarshal decoded on a type error.
func decodeTopicMark(raw []byte, err error) topicMark {
	var mark topicMark
	if err == nil {
		_ = json.Unmarshal(raw, &mark)
	}
	return mark
}

// distillSummaryHash reads a chat summary's digest without keeping its text in the cache.
func (s *Store) distillSummaryHash(id string) string {
	return s.distillHashes.read(distillSourceKey{KindChat, id}, s.path(KindChat, id, "summary.md"), hashDistillSummary)
}

// hashDistillSummary uses any bytes returned with a read error, as Store.Summary does. An empty summary has no digest.
func hashDistillSummary(raw []byte, _ error) string {
	sum := strings.TrimSpace(string(raw))
	if sum == "" {
		return ""
	}
	return summaryHash(sum)
}

// distillLogCount keeps the number of project timeline entries and the header the archive's zone gives (logHeader),
// which settleLogLocked compares to decide whether the timeline is current.
type distillLogCount struct {
	lines  int
	header string
}

// distillLogLines reuses the scan's path stat and checks the zone so a hit can skip even the header read. On a miss
// it settles the log and opens it under the archive locks, then releases them before scanning the open file.
func (s *Store) distillLogLines(slug, path string, info os.FileInfo) int {
	key := distillSourceKey{KindProject, slug}
	c := &s.distillLogCounts
	s.lockArchive()
	c.mu.Lock()
	defer c.mu.Unlock()
	header := logHeader(s.zoneLocked())
	if saved, ok := c.match(key, info); ok && saved.header == header {
		s.unlockArchive()
		return saved.lines
	}
	delete(c.entries, key)
	c.reads++
	_, settleErr := s.settleLogLocked(slug)
	f, err := os.Open(path)
	s.unlockArchive()
	if err != nil {
		return 0
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return 0
	}
	count := distillLogCount{header: header}
	err = scanLogFile(f, before.Size(), func([]byte) bool {
		count.lines++
		return true
	})
	// The scan still uses lines read after a failed settle or before a read error, as scanLog does.
	if settleErr == nil && err == nil {
		c.remember(key, f, before, count)
	}
	return count.lines
}
