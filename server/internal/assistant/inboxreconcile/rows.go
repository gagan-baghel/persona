package inboxreconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type rowWriter interface {
	PutInboxItem(context.Context, string, []byte, time.Time, *time.Time) error
}

type receiptWriter interface {
	SaveExternalInboxItems(context.Context, []db.InboxRow, []assistantwire.ExternalInboxEvent, time.Time) error
}

// inboxBatchStore is an inboxStore that writes many items in one round trip (the database's PutInboxItems).
type inboxBatchStore interface {
	PutInboxItems(ctx context.Context, rows []db.InboxRow) error
}

type conversationInboxStore interface {
	PutConversationInboxItems(ctx context.Context, machine, session string, rows []db.InboxRow) error
}

const maxPoisonEntries = 512

type poisonEntryKey struct {
	store string
	id    string
	hash  [sha256.Size]byte
}

// poisonQuarantine remembers rows whose exact (store, id, data) bytes failed with a
// permanent PostgreSQL data-encoding error (SQLSTATE 22P05 / 22021) or key-level NUL
// rejection (ErrSettingJSONBNULKey). Quarantined rows are excluded from subsequent batch
// writes and reported as failed without hitting the database or spamming logs until
// their payload changes or another write for the same ID succeeds.
type poisonQuarantine struct {
	hasAny  atomic.Bool
	mu      sync.Mutex
	entries map[poisonEntryKey]struct{}
	order   []poisonEntryKey
}

var defaultPoisonQuarantine poisonQuarantine

func storeTag(st rowWriter) string {
	if st == nil {
		return ""
	}
	v := reflect.ValueOf(st)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		if v.IsNil() {
			return ""
		}
		return v.Type().String() + ":" + strconv.FormatUint(uint64(v.Pointer()), 16)
	default:
		return ""
	}
}

func (q *poisonQuarantine) key(tag string, row db.InboxRow) poisonEntryKey {
	return poisonEntryKey{store: tag, id: row.ID, hash: sha256.Sum256(row.Data)}
}

func (q *poisonQuarantine) anyQuarantined(tag string, rows []db.InboxRow) bool {
	if tag == "" || !q.hasAny.Load() {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, row := range rows {
		if _, ok := q.entries[q.key(tag, row)]; ok {
			return true
		}
	}
	return false
}

func (q *poisonQuarantine) partition(tag string, rows []db.InboxRow) ([]db.InboxRow, map[string]bool) {
	if tag == "" || !q.hasAny.Load() {
		return rows, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var live []db.InboxRow
	var failed map[string]bool
	for i, row := range rows {
		if _, ok := q.entries[q.key(tag, row)]; ok {
			if failed == nil {
				failed = map[string]bool{}
				live = append(live, rows[:i]...)
			}
			failed[row.ID] = true
			continue
		}
		if failed != nil {
			live = append(live, row)
		}
	}
	if failed == nil {
		return rows, nil
	}
	return live, failed
}

func (q *poisonQuarantine) mark(tag string, row db.InboxRow) {
	if tag == "" {
		return
	}
	k := q.key(tag, row)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.entries == nil {
		q.entries = map[poisonEntryKey]struct{}{}
	}
	if _, exists := q.entries[k]; exists {
		return
	}
	for len(q.order) >= maxPoisonEntries {
		oldest := q.order[0]
		q.order = q.order[1:]
		delete(q.entries, oldest)
	}
	q.entries[k] = struct{}{}
	q.order = append(q.order, k)
	q.hasAny.Store(true)
}

func (q *poisonQuarantine) clearID(tag, id string) {
	if tag == "" || !q.hasAny.Load() {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.order[:0]
	for _, k := range q.order {
		if k.store == tag && k.id == id {
			delete(q.entries, k)
			continue
		}
		kept = append(kept, k)
	}
	q.order = kept
	q.hasAny.Store(len(q.entries) > 0)
}

func (q *poisonQuarantine) clearRows(tag string, rows []db.InboxRow) {
	if tag == "" || !q.hasAny.Load() {
		return
	}
	ids := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		ids[row.ID] = struct{}{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.order[:0]
	for _, k := range q.order {
		if k.store == tag {
			if _, ok := ids[k.id]; ok {
				delete(q.entries, k)
				continue
			}
		}
		kept = append(kept, k)
	}
	q.order = kept
	q.hasAny.Store(len(q.entries) > 0)
}

// isPermanentDataError reports PostgreSQL data-encoding failures and DB-side
// object-key NUL rejections that will never succeed when retried with the same bytes.
func isPermanentDataError(err error) bool {
	if errors.Is(err, db.ErrSettingJSONBNULKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "22P05", "22021":
			return true
		}
	}
	return false
}

func markFailed(failed map[string]bool, id string) map[string]bool {
	if failed == nil {
		failed = map[string]bool{}
	}
	failed[id] = true
	return failed
}

func logRowFailure(logf func(string, ...any), tag string, row db.InboxRow, err error, suffix string) {
	if isPermanentDataError(err) {
		defaultPoisonQuarantine.mark(tag, row)
		if suffix != "" {
			logf("inbox: save %s %s failed with permanent data error (quarantined until payload changes): %v", row.ID, suffix, err)
			return
		}
		logf("inbox: save %s failed with permanent data error (quarantined until payload changes): %v", row.ID, err)
		return
	}
	if suffix != "" {
		logf("inbox: save %s %s: %v", row.ID, suffix, err)
		return
	}
	logf("inbox: save %s: %v", row.ID, err)
}

// PutRows writes rows in one go when the store can (a round's hundreds are one round trip, not hundreds); when
// that fails, or the store can't, each row is written on its own so one that fails does not keep the others out.
// Rows whose exact bytes hit a permanent data-encoding error (SQLSTATE 22P05 / 22021 or ErrSettingJSONBNULKey)
// are quarantined until their payload changes so a single poison item cannot break later batches or trigger a
// retry storm. It returns the ids that were not written anywhere.
func PutRows(ctx context.Context, st rowWriter, routing receiptWriter, source [2]string, post bool, logf func(string, ...any), rollback []db.InboxRow, rows []db.InboxRow, events map[string][]assistantwire.ExternalInboxEvent, now time.Time) map[string]bool {
	tag := storeTag(st)
	if post {
		if guarded, ok := st.(conversationInboxStore); ok {
			if defaultPoisonQuarantine.anyQuarantined(tag, rows) {
				return rejected(rows)
			}
			if err := guarded.PutConversationInboxItems(ctx, source[0], source[1], rows); err != nil {
				if len(rows) == 1 && isPermanentDataError(err) {
					defaultPoisonQuarantine.mark(tag, rows[0])
					logf("inbox: save assistant post %s failed with permanent data error (quarantined until payload changes): %v", rows[0].ID, err)
				} else {
					logf("inbox: save assistant post: %v", err)
				}
				return rejected(rows) // never retry a rejected post through the unguarded writer
			}
			defaultPoisonQuarantine.clearRows(tag, rows)
			return nil
		}
	}
	if rollback != nil {
		if defaultPoisonQuarantine.anyQuarantined(tag, rows) {
			return rejected(rows)
		}
		// A manual merge is a single transaction. Never downgrade a rejected batch
		// to independent writes. Single-row test/legacy stores need compensation.
		if bs, ok := st.(inboxBatchStore); ok {
			if err := bs.PutInboxItems(ctx, rows); err != nil {
				if len(rows) == 1 && isPermanentDataError(err) {
					defaultPoisonQuarantine.mark(tag, rows[0])
					logf("inbox: save merge %s failed with permanent data error (quarantined until payload changes): %v", rows[0].ID, err)
				} else {
					logf("inbox: save merge: %v", err)
				}
				return rejected(rows)
			}
			defaultPoisonQuarantine.clearRows(tag, rows)
			return nil
		}
		for i, r := range rows {
			if err := st.PutInboxItem(ctx, r.ID, r.Data, r.UpdatedAt, r.DoneAt); err != nil {
				if isPermanentDataError(err) {
					defaultPoisonQuarantine.mark(tag, r)
					logf("inbox: merge %s failed with permanent data error (quarantined until payload changes): %v", r.ID, err)
				} else {
					logf("inbox: merge %s: %v", r.ID, err)
				}
				for _, prev := range rollback[:i] {
					if err := st.PutInboxItem(context.WithoutCancel(ctx), prev.ID, prev.Data, prev.UpdatedAt, prev.DoneAt); err != nil {
						logf("inbox: restore %s: %v", prev.ID, err)
					}
				}
				return rejected(rows)
			}
		}
		defaultPoisonQuarantine.clearRows(tag, rows)
		return nil
	}
	if len(events) != 0 {
		if routing != nil {
			live, failed := defaultPoisonQuarantine.partition(tag, rows)
			if len(live) == 0 {
				return failed
			}
			if len(live) > 1 {
				var all []assistantwire.ExternalInboxEvent
				for _, row := range live {
					all = append(all, events[row.ID]...)
				}
				if err := routing.SaveExternalInboxItems(ctx, live, all, now); err == nil {
					defaultPoisonQuarantine.clearRows(tag, live)
					return failed
				} else {
					logf("inbox: persist external routing receipts: %v (one by one)", err)
				}
			}
			for _, row := range live {
				if err := routing.SaveExternalInboxItems(ctx, []db.InboxRow{row}, events[row.ID], now); err != nil {
					logRowFailure(logf, tag, row, err, "with source receipts")
					failed = markFailed(failed, row.ID)
				} else {
					defaultPoisonQuarantine.clearID(tag, row.ID)
				}
			}
			return failed
		}
	}
	live, failed := defaultPoisonQuarantine.partition(tag, rows)
	if len(live) == 0 {
		return failed
	}
	if bs, ok := st.(inboxBatchStore); ok && len(live) > 1 {
		err := bs.PutInboxItems(ctx, live)
		if err == nil {
			defaultPoisonQuarantine.clearRows(tag, live)
			return failed
		}
		logf("inbox: save %d items at once: %v (one by one)", len(live), err)
	}
	for _, r := range live {
		if err := st.PutInboxItem(ctx, r.ID, r.Data, r.UpdatedAt, r.DoneAt); err != nil {
			logRowFailure(logf, tag, r, err, "")
			failed = markFailed(failed, r.ID)
		} else {
			defaultPoisonQuarantine.clearID(tag, r.ID)
		}
	}
	return failed
}

func rejected(rows []db.InboxRow) map[string]bool {
	failed := map[string]bool{}
	for _, r := range rows {
		failed[r.ID] = true
	}
	return failed
}
