package inboxview

import (
	"crypto/rand"
	"encoding/hex"
	"hash/maphash"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	// SnapshotsMax is the maximum number of delta cursor snapshots kept in memory.
	SnapshotsMax = 16
	// SnapshotTTL is how long an unused delta cursor snapshot stays valid.
	SnapshotTTL = time.Hour
)

// Shape identifies the query options, role, and language of one Inbox list response.
// A delta cursor only matches a snapshot with the exact same Shape.
type Shape struct {
	all, lean, owner, omitFolded bool
	lang                         i18n.Lang
}

// NewShape builds a Shape for delta cursor lookup.
func NewShape(all, lean, owner, omitFolded bool, lang i18n.Lang) Shape {
	return Shape{all: all, lean: lean, owner: owner, omitFolded: omitFolded, lang: lang}
}

// Snapshot is one kept Inbox list cursor snapshot: per-item hashes and whole-list hash.
type Snapshot struct {
	n     uint64
	shape Shape
	whole uint64
	items map[string]rowHash
	used  time.Time
}

type rowHash struct {
	sum   uint64
	index int
}

// Snapshots retains recent Inbox list snapshots for GET /api/v1/inbox?since= delta responses.
type Snapshots struct {
	mu     sync.Mutex
	once   sync.Once
	seed   maphash.Seed
	epoch  string
	next   uint64
	latest *completed
	kept   []*Snapshot // least recently returned first
}

func (k *Snapshots) start() {
	k.once.Do(func() {
		k.seed = maphash.MakeSeed()
		var b [6]byte
		_, _ = rand.Read(b[:])
		k.epoch = hex.EncodeToString(b[:])
	})
}

// Cursor formats the opaque cursor token for sn.
func (k *Snapshots) Cursor(sn *Snapshot) string {
	k.start()
	return k.epoch + "." + strconv.FormatUint(sn.n, 10)
}

// Find returns the kept snapshot named by cursor for shape, or nil when absent, expired, or mismatched.
func (k *Snapshots) Find(cursor string, shape Shape, now time.Time) *Snapshot {
	k.start()
	epoch, num, ok := strings.Cut(cursor, ".")
	if !ok || epoch != k.epoch {
		return nil
	}
	n, err := strconv.ParseUint(num, 10, 64)
	if err != nil {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.expire(now)
	for _, sn := range k.kept {
		if sn.n == n && sn.shape == shape {
			return sn
		}
	}
	return nil
}

// Note records the list answered at now and returns its snapshot, reusing an identical kept snapshot when present.
func (k *Snapshots) Note(shape Shape, ids []string, raw [][]byte, now time.Time) *Snapshot {
	k.start()
	return k.note(prepare(k.seed, shape, ids, raw, nil, nil), now, false)
}

func (k *Snapshots) note(p *completed, now time.Time, retain bool) *Snapshot {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.expire(now)
	if retain {
		k.latest = p
	}
	for i, sn := range k.kept {
		if sn.shape == p.shape && sn.whole == p.whole && len(sn.items) == len(p.items) {
			// Another shape can change on every push while this list stays the same.
			// Keep the cursor we return, not an old one used only as a delta base.
			if now.After(sn.used) {
				sn.used = now
			}
			k.kept = append(slices.Delete(k.kept, i, i+1), sn)
			return sn
		}
	}
	k.next++
	sn := &Snapshot{n: k.next, shape: p.shape, whole: p.whole, items: p.items, used: now}
	if len(k.kept) == SnapshotsMax {
		k.kept = slices.Delete(k.kept, 0, 1)
	}
	k.kept = append(k.kept, sn)
	return sn
}

func (k *Snapshots) expire(now time.Time) {
	keep := k.kept[:0]
	for _, sn := range k.kept {
		if now.Sub(sn.used) < SnapshotTTL {
			keep = append(keep, sn)
		}
	}
	clear(k.kept[len(keep):])
	k.kept = keep
}
