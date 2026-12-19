package convtags

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

const BookKey = "assistant.conversation_tags"

// Records is the stored book, keyed by conversation ID. A published record is immutable; edits replace it.
type Records map[string]*record

type record struct {
	MachineID string    `json:"machine_id"`
	Tags      []string  `json:"tags"`
	At        time.Time `json:"at"`
	By        string    `json:"by"`
}

func (r *record) tags() []string {
	if r == nil {
		return nil
	}
	return r.Tags
}

func (rs Records) put(machine, id string, tags []string, by string) {
	if len(tags) == 0 {
		delete(rs, id)
		return
	}
	rs[id] = &record{MachineID: machine, Tags: slices.Clone(tags), At: time.Now().UTC(), By: by}
}

// Book is the local last-published copy. A nil map is cold; a loaded empty book is non-nil.
type Book[P any] struct {
	mu        sync.Mutex
	records   Records
	paired    *P          // non-nil only when this profile and records were read in one view
	pending   *int64      // revision before an unacknowledged write; zero is a real revision
	staleView atomic.Bool // a refused comparison: the next list read needs the stored pair
}

// A book loaded or written on its own no longer proves anything about the profile in a list response.
func (b *Book[P]) replaceLocked(records Records) { b.records, b.paired = records, nil }

// Unpair keeps independently confirmed tags for manager snapshots. A receipt for a separate
// profile field cannot certify that the previous joint view still has the right profile.
func (b *Book[P]) Unpair() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.paired = nil
}

func (b *Book[P]) refuseStale() error {
	b.staleView.Store(true)
	return ErrGroupsChanged
}

func (b *Book[P]) invalidateLocked(before int64) {
	b.replaceLocked(nil)
	b.pending = &before
}

// Cached snapshots the current records without loading the book. Writers never mutate a record in a snapshot.
func (b *Book[P]) Cached() (Records, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != nil {
		return nil, false
	}
	return maps.Clone(b.records), b.records != nil
}

// Records snapshots the current map, loading it only on a cold read. A failed read leaves it cold.
func (b *Book[P]) Records(ctx context.Context, h platform.Base) (Records, bool) {
	if records, ok := b.Cached(); ok {
		return records, true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.loadLocked(ctx, h.Store()); err != nil {
		h.Logf("load conversation tags: %v", err)
		return nil, false
	}
	return maps.Clone(b.records), true
}

// Membership keeps one immutable version of the book for an assistant GET. Its zero value
// leaves rows from an older manager alone; a loaded empty book clears their tags.
type Membership struct{ rows Records }

func (m Membership) Apply(rows []proto.Session, manager string, sameMachine func(string, string) bool) {
	if m.rows == nil {
		return
	}
	for i := range rows {
		row := &rows[i]
		if row.Manager != "" && row.Manager != manager {
			continue
		}
		row.Tags = nil
		if rec := m.rows[row.SessionID]; rec != nil && sameMachine(row.MachineID, rec.MachineID) {
			row.Tags = RowTags(rec.Tags)
		}
	}
}

// LegacyViewOK reports whether a store without revisions may use the tags in its fleet publication.
func (b *Book[P]) LegacyViewOK() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pending == nil && !b.staleView.Load()
}

func (b *Book[P]) loadLocked(ctx context.Context, st platform.Store) error {
	if b.pending != nil {
		if err := settings.WaitForWrite(ctx, st, BookKey, *b.pending); err != nil {
			return err
		}
	} else if b.records != nil {
		return nil
	}
	records, err := readBook(ctx, st)
	if err == nil {
		b.replaceLocked(records)
		b.pending = nil
	}
	return err
}

func readBook(ctx context.Context, st platform.Store) (Records, error) {
	var rows Records
	if st != nil {
		if _, err := st.Setting(ctx, BookKey, &rows); err != nil {
			return nil, err
		}
	}
	if rows == nil {
		rows = Records{}
	}
	return rows, nil
}
