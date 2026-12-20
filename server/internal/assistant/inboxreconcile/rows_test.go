package inboxreconcile_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type fakeInboxWriter struct {
	mu           sync.Mutex
	batchCalls   int
	singleCalls  map[string]int
	receiptCalls int
	postCalls    int
	failByID     map[string]error
	saved        map[string][]byte
	savedReceipt map[string][]byte
	postErr      error
}

func newFakeInboxWriter() *fakeInboxWriter {
	return &fakeInboxWriter{
		singleCalls:  map[string]int{},
		failByID:     map[string]error{},
		saved:        map[string][]byte{},
		savedReceipt: map[string][]byte{},
	}
}

func (f *fakeInboxWriter) PutInboxItem(_ context.Context, id string, data []byte, _ time.Time, _ *time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.singleCalls[id]++
	if err := f.failByID[id]; err != nil {
		return err
	}
	f.saved[id] = append([]byte(nil), data...)
	return nil
}

func (f *fakeInboxWriter) PutInboxItems(_ context.Context, rows []db.InboxRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchCalls++
	for _, r := range rows {
		if err := f.failByID[r.ID]; err != nil {
			return err
		}
	}
	for _, r := range rows {
		f.saved[r.ID] = append([]byte(nil), r.Data...)
	}
	return nil
}

func (f *fakeInboxWriter) SaveExternalInboxItems(_ context.Context, rows []db.InboxRow, _ []w.ExternalInboxEvent, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.receiptCalls++
	for _, r := range rows {
		if err := f.failByID[r.ID]; err != nil {
			return err
		}
	}
	for _, r := range rows {
		f.savedReceipt[r.ID] = append([]byte(nil), r.Data...)
	}
	return nil
}

func (f *fakeInboxWriter) PutConversationInboxItems(_ context.Context, _, _ string, rows []db.InboxRow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.postCalls++
	if f.postErr != nil {
		return f.postErr
	}
	for _, r := range rows {
		f.saved[r.ID] = append([]byte(nil), r.Data...)
	}
	return nil
}

func TestPutRowsQuarantinesPermanentDataErrorsAcrossBatches(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"SQLSTATE 22P05", &pgconn.PgError{Code: "22P05", Message: "unsupported Unicode escape sequence"}},
		{"SQLSTATE 22021", &pgconn.PgError{Code: "22021", Message: "invalid byte sequence for encoding UTF8"}},
		{"NUL object key", fmt.Errorf("wrap: %w", db.ErrSettingJSONBNULKey)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newFakeInboxWriter()
			st.failByID["poison"] = tc.err
			var logs []string
			logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			now := time.Now().UTC()

			poison := db.InboxRow{ID: "poison", Data: []byte(`{"id":"poison","bad":1}`), UpdatedAt: now}
			good1 := db.InboxRow{ID: "good-1", Data: []byte(`{"id":"good-1"}`), UpdatedAt: now}
			good2 := db.InboxRow{ID: "good-2", Data: []byte(`{"id":"good-2"}`), UpdatedAt: now}

			// First batch fails, falls back once to save healthy rows, and quarantines the poison row.
			failed := inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{good1, poison, good2}, nil, now)
			if !failed["poison"] || len(failed) != 1 {
				t.Fatalf("first failed = %v, want only poison", failed)
			}
			if _, ok := st.saved["good-1"]; !ok {
				t.Fatal("good-1 was not saved during fallback")
			}
			if _, ok := st.saved["good-2"]; !ok {
				t.Fatal("good-2 was not saved during fallback")
			}
			if st.batchCalls != 1 || st.singleCalls["poison"] != 1 {
				t.Fatalf("first calls: batch=%d poisonSingle=%d, want 1 and 1", st.batchCalls, st.singleCalls["poison"])
			}

			// Subsequent batches exclude the quarantined poison row so healthy rows commit in one round trip.
			good3 := db.InboxRow{ID: "good-3", Data: []byte(`{"id":"good-3"}`), UpdatedAt: now}
			logsBefore := len(logs)
			failed = inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{poison, good1, good3}, nil, now)
			if !failed["poison"] || len(failed) != 1 {
				t.Fatalf("second failed = %v, want only poison", failed)
			}
			if st.batchCalls != 2 || st.singleCalls["poison"] != 1 || st.singleCalls["good-3"] != 0 {
				t.Fatalf("second calls: batch=%d poisonSingle=%d good3Single=%d, want 2, 1, 0", st.batchCalls, st.singleCalls["poison"], st.singleCalls["good-3"])
			}
			if len(logs) != logsBefore {
				t.Fatalf("quarantined row spammed logs: %v", logs[logsBefore:])
			}

			// Sending only the quarantined row performs zero DB calls and zero logs.
			failed = inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{poison}, nil, now)
			if !failed["poison"] || st.singleCalls["poison"] != 1 || len(logs) != logsBefore {
				t.Fatalf("solo poison retry: failed=%v single=%d logs=%v", failed, st.singleCalls["poison"], logs[logsBefore:])
			}

			// Changing the payload lifts quarantine and persists once the error is gone.
			delete(st.failByID, "poison")
			fixed := db.InboxRow{ID: "poison", Data: []byte(`{"id":"poison","fixed":true}`), UpdatedAt: now}
			failed = inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{fixed}, nil, now)
			if len(failed) != 0 {
				t.Fatalf("fixed payload failed = %v", failed)
			}
			if string(st.saved["poison"]) != string(fixed.Data) {
				t.Fatalf("saved poison = %q, want %q", st.saved["poison"], fixed.Data)
			}
		})
	}
}

func TestPutRowsDoesNotQuarantineTransientErrors(t *testing.T) {
	st := newFakeInboxWriter()
	st.failByID["row-1"] = &pgconn.PgError{Code: "40001", Message: "could not serialize access"}
	logf := func(string, ...any) {}
	now := time.Now().UTC()
	row := db.InboxRow{ID: "row-1", Data: []byte(`{"id":"row-1"}`), UpdatedAt: now}

	for attempt := 1; attempt <= 2; attempt++ {
		failed := inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{row}, nil, now)
		if !failed["row-1"] || st.singleCalls["row-1"] != attempt {
			t.Fatalf("attempt %d: failed=%v calls=%d, want retry on transient error", attempt, failed, st.singleCalls["row-1"])
		}
	}

	delete(st.failByID, "row-1")
	if failed := inboxreconcile.PutRows(t.Context(), st, nil, [2]string{}, false, logf, nil, []db.InboxRow{row}, nil, now); len(failed) != 0 {
		t.Fatalf("recovery write failed: %v", failed)
	}
}

func TestPutRowsQuarantinesExternalReceiptsAndAtomicPaths(t *testing.T) {
	st := newFakeInboxWriter()
	st.failByID["poison"] = &pgconn.PgError{Code: "22P05", Message: "unsupported Unicode escape sequence"}
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	now := time.Now().UTC()

	poison := db.InboxRow{ID: "poison", Data: []byte(`{"id":"poison"}`), UpdatedAt: now}
	good := db.InboxRow{ID: "good", Data: []byte(`{"id":"good"}`), UpdatedAt: now}
	events := map[string][]w.ExternalInboxEvent{
		"poison": {{Key: "k-poison"}},
		"good":   {{Key: "k-good"}},
	}

	// First receipt batch falls back to single rows and quarantines poison.
	failed := inboxreconcile.PutRows(t.Context(), st, st, [2]string{}, false, logf, nil, []db.InboxRow{good, poison}, events, now)
	if !failed["poison"] || len(failed) != 1 {
		t.Fatalf("receipt first failed = %v, want only poison", failed)
	}
	if _, ok := st.savedReceipt["good"]; !ok {
		t.Fatal("good receipt row was not saved")
	}
	// 1 batch + 2 single fallback calls = 3.
	if st.receiptCalls != 3 {
		t.Fatalf("receiptCalls = %d, want 3", st.receiptCalls)
	}

	// Next receipt batch skips poison entirely and commits good in one batch call.
	failed = inboxreconcile.PutRows(t.Context(), st, st, [2]string{}, false, logf, nil, []db.InboxRow{good, poison}, events, now)
	if !failed["poison"] || len(failed) != 1 || st.receiptCalls != 4 {
		t.Fatalf("receipt second: failed=%v calls=%d, want poison and 4 calls", failed, st.receiptCalls)
	}

	// Single-row guarded post with permanent error is called once and then quarantined without unguarded fallback.
	postStore := newFakeInboxWriter()
	postStore.postErr = &pgconn.PgError{Code: "22P05", Message: "unsupported Unicode escape sequence"}
	postRow := db.InboxRow{ID: "post-poison", Data: []byte(`{"id":"post-poison"}`), UpdatedAt: now}
	failed = inboxreconcile.PutRows(t.Context(), postStore, nil, [2]string{"m", "s"}, true, logf, nil, []db.InboxRow{postRow}, nil, now)
	if !failed["post-poison"] || postStore.postCalls != 1 || postStore.singleCalls["post-poison"] != 0 {
		t.Fatalf("first post: failed=%v postCalls=%d unguarded=%d", failed, postStore.postCalls, postStore.singleCalls["post-poison"])
	}
	failed = inboxreconcile.PutRows(t.Context(), postStore, nil, [2]string{"m", "s"}, true, logf, nil, []db.InboxRow{postRow}, nil, now)
	if !failed["post-poison"] || postStore.postCalls != 1 {
		t.Fatalf("second post: failed=%v postCalls=%d, want quarantined", failed, postStore.postCalls)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "quarantined until payload changes") {
		t.Fatalf("expected quarantine log message, got %v", logs)
	}
}
