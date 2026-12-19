package kbhistory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// The history import's reusable media staging, under history/media-staging/ (excluded from KB backups like
// attachments/): downloaded page images whose page write did not finish (a timeout or stop aborts the page before
// its day files are merged) keep their bytes here keyed by (source, chat, media reference). On the resume the
// same reference is copied into the Engine's own staging temp file, which still hashes the bytes and places them
// in attachments/by-hash with content deduplication; the source is not asked again for an image already saved.
//
// This replaces the pre-#26477 skip that stat'd the deterministic chat attachment destination: attachment
// staging now uses a fresh random temp path per download and moves the payload straight into the content-addressed
// pool, so a path stat could no longer associate an already-fetched reference with its bytes (#26616).
//
// Entries are removed once their page is written, expire after mediaStagingTTL, and the directory is capped at
// mediaStagingMaxBytes with the oldest entries evicted first. The cache is rebuildable from the source, so losing
// it only costs the re-fetch the feature avoids.
const (
	MediaStagingDirName = "media-staging"
	mediaStagingTTL     = 24 * time.Hour
)

// mediaStagingMaxBytes bounds the cache across aborted pages; one media payload is at most
// history.ArchiveMediaMost (20 MiB). A package var so tests can exercise the cap.
var mediaStagingMaxBytes int64 = 2 << 30

// mediaStagingEnvelope is the on-disk entry: the media response's MIME and raw bytes (base64 in JSON).
type mediaStagingEnvelope struct {
	Mime  string `json:"mime"`
	Data  []byte `json:"data"`
	Saved int64  `json:"saved_at_unix"`
}

func mediaStagingDir(data string) string { return filepath.Join(Dir(data), MediaStagingDirName) }

// mediaStagingKey keys an entry by the exact source/chat/reference identity the download call uses. The reference
// is the connector's media id (e.g. "img-25"), not a path the source may reuse across chats.
func mediaStagingKey(source, chat, ref string) string {
	h := sha256.Sum256([]byte(source + "\x00" + chat + "\x00" + ref))
	return hex.EncodeToString(h[:])
}

func mediaStagingPath(data, source, chat, ref string) string {
	return filepath.Join(mediaStagingDir(data), mediaStagingKey(source, chat, ref))
}

// storeMediaStaging persists one validated image response atomically (0600). Empty payloads are ignored: only
// bytes that passed the image and size checks are staged.
func storeMediaStaging(data, source, chat, ref string, m history.Media, now time.Time) error {
	if len(m.Data) == 0 {
		return nil
	}
	raw, err := json.Marshal(mediaStagingEnvelope{Mime: m.Mime, Data: m.Data, Saved: now.Unix()})
	if err != nil {
		return err
	}
	return writeFileAtomic(mediaStagingPath(data, source, chat, ref), raw)
}

// loadMediaStaging returns the staged media for a reference. A missing or unreadable entry is a cache miss: the
// caller fetches from the source as usual.
func loadMediaStaging(data, source, chat, ref string) (history.Media, bool) {
	raw, err := os.ReadFile(mediaStagingPath(data, source, chat, ref))
	if err != nil {
		return history.Media{}, false
	}
	var env mediaStagingEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Data) == 0 {
		return history.Media{}, false
	}
	return history.Media{Mime: env.Mime, Data: env.Data}, true
}

// removeMediaStaging drops one entry after its page was written; a missing entry is not an error.
func removeMediaStaging(data, source, chat, ref string) error {
	err := os.Remove(mediaStagingPath(data, source, chat, ref))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// mediaStagingPage tracks the references one page's download touched, so a successfully written page can release
// its staging entries while an aborted page keeps them for the resume.
type mediaStagingPage struct {
	data   string
	source string
	chat   string
	refs   []string
	seen   map[string]bool
}

func newMediaStagingPage(data, source, chat string) *mediaStagingPage {
	return &mediaStagingPage{data: data, source: source, chat: chat, seen: map[string]bool{}}
}

func (p *mediaStagingPage) add(ref string) {
	if p == nil || ref == "" || p.seen[ref] {
		return
	}
	p.seen[ref] = true
	p.refs = append(p.refs, ref)
}

// commit releases every entry this page staged or reused after the page's day files were written.
func (p *mediaStagingPage) commit() {
	if p == nil {
		return
	}
	for _, ref := range p.refs {
		_ = removeMediaStaging(p.data, p.source, p.chat, ref)
	}
}

// pruneMediaStaging removes crashed atomic-write temps and entries older than the TTL, then evicts oldest entries
// until the directory is within the byte cap. It is best-effort maintenance called once per page download.
func pruneMediaStaging(data string, now time.Time) error {
	root := mediaStagingDir(data)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type stagedFile struct {
		name string
		mod  time.Time
		size int64
	}
	var files []stagedFile
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") { // writeFileAtomic's ".<base>.*.tmp" leftovers
			_ = os.Remove(filepath.Join(root, name))
			continue
		}
		files = append(files, stagedFile{name: name, mod: info.ModTime(), size: info.Size()})
		total += info.Size()
	}
	var live []stagedFile
	for _, f := range files {
		if now.Sub(f.mod) > mediaStagingTTL {
			_ = os.Remove(filepath.Join(root, f.name))
			total -= f.size
			continue
		}
		live = append(live, f)
	}
	sort.Slice(live, func(i, j int) bool { return live[i].mod.Before(live[j].mod) })
	for _, f := range live {
		if total <= mediaStagingMaxBytes {
			break
		}
		_ = os.Remove(filepath.Join(root, f.name))
		total -= f.size
	}
	return nil
}
