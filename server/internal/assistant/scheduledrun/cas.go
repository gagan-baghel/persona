package scheduledrun

import (
	"context"
	"errors"
	"sync"
)

// Store is the settings persistence needed by a durable CAS document.
type Store interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// CASStore is the compare-and-swap capability of a settings store.
type CASStore interface {
	CompareSetting(ctx context.Context, key string, revision int64, value any) (bool, error)
}

// Revisioned is a durable document with an optimistic-concurrency revision.
type Revisioned interface {
	RevisionNumber() int64
	SetRevisionNumber(int64)
}

var (
	// ErrStore reports that durable settings are unavailable.
	ErrStore = errors.New("delayed wait store unavailable")
	// ErrConflict reports that CAS stayed contended through its bounded retries.
	ErrConflict = errors.New("delayed wait update kept conflicting")
)

// UpdateCAS serializes local writers and fences managers by document revision. A store without CAS retains the
// put-based compatibility path used by small stores.
func UpdateCAS[T Revisioned](ctx context.Context, st Store, mu sync.Locker, key string, newDoc func() T, change func(T) (bool, error)) error {
	if st == nil {
		return ErrStore
	}
	mu.Lock()
	defer mu.Unlock()
	for range 32 {
		doc := newDoc()
		if _, err := st.Setting(ctx, key, doc); err != nil {
			return err
		}
		changed, err := change(doc)
		if err != nil || !changed {
			return err
		}
		revision := doc.RevisionNumber()
		doc.SetRevisionNumber(revision + 1)
		if cas, ok := st.(CASStore); ok {
			saved, err := cas.CompareSetting(ctx, key, revision, doc)
			if err != nil {
				return err
			}
			if saved {
				return nil
			}
			continue
		}
		return st.PutSetting(ctx, key, doc)
	}
	return ErrConflict
}
