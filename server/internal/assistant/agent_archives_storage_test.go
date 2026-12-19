//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

type archiveFailStore struct {
	*fleetMem
	failRead, failWrite bool
}

func (s *archiveFailStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == agentArchivesKey && s.failRead {
		return false, errors.New("archive read failed")
	}
	return s.fleetMem.Setting(ctx, key, out)
}
func (s *archiveFailStore) PutSetting(ctx context.Context, key string, value any) error {
	if key == agentArchivesKey && s.failWrite {
		return errors.New("archive write failed")
	}
	return s.fleetMem.PutSetting(ctx, key, value)
}

func TestAgentSessionArchiveStorageFailure(t *testing.T) {
	ft, rows := archiveTestService(t)
	h := ft.s
	mid := "mac"
	store := &archiveFailStore{fleetMem: ft.st, failRead: true}
	h.setStore(func() Store { return store })
	if w := archiveRequest(h, mid, "codex-session", roleFull, true); w.Code != 500 {
		t.Fatalf("read failure: %d", w.Code)
	}
	store.failRead, store.failWrite = false, true
	if w := archiveRequest(h, mid, "codex-session", roleFull, true); w.Code != 500 {
		t.Fatalf("write failure: %d", w.Code)
	}
	if len(archiveRows(t, h)) != 0 {
		t.Fatal("failed write changed visibility")
	}
	store.failWrite = false
	if w := archiveRequest(h, mid, "codex-session", roleFull, true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	store.failWrite = true
	if w := archiveRequest(h, mid, "codex-session", roleFull, false); w.Code != 500 {
		t.Fatalf("failed restore: %d", w.Code)
	}
	if !h.agentArchives.records[runtimeListID(mid, "codex-session")].Archived {
		t.Fatal("failed restore committed in memory")
	}
	// A failed automatic restore must be retried even after the source goes idle.
	rows[1].Status = proto.StatusWorking
	ft.d.setSessions(mid, rows)
	h.decorated(mid)
	rows[1].Status = proto.StatusOffline
	store.failWrite = false
	ft.d.setSessions(mid, rows)
	h.decorated(mid)
	if len(archiveRows(t, h)) != 0 {
		t.Fatal("busy observation lost after write failure")
	}
}

// archiveStall is m whose agent archive reads (read) or writes (!read) run stall instead.
func archiveStall(m *fleetMem, read bool, stall func(ctx context.Context) error) *fleetOver {
	return &fleetOver{fleetMem: m, setting: func(ctx context.Context, key string, out any) (bool, error) {
		if key == agentArchivesKey && read {
			return false, stall(ctx)
		}
		return m.Setting(ctx, key, out)
	}, putSetting: func(ctx context.Context, key string, value any) error {
		if key == agentArchivesKey && !read {
			return stall(ctx)
		}
		return m.PutSetting(ctx, key, value)
	}}
}

func TestAgentSessionArchiveBoundedStorageAndLock(t *testing.T) {
	for _, read := range []bool{true, false} {
		name := "write"
		if read {
			name = "read"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { // the mutation's second of deadline passes on the fake clock
				ft, rows := archiveTestService(t)
				h := ft.s
				mid := "mac"
				if !read {
					ft.d.setSessions(mid, rows)
					h.decorated(mid)
				}
				entered := make(chan struct{})
				store := archiveStall(ft.st, read, func(ctx context.Context) error {
					close(entered)
					<-ctx.Done()
					return ctx.Err()
				})
				h.setStore(func() Store { return store })
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- h.noteAgentArchive(ctx, rows[0], true) }()
				<-entered
				// A contending paginated/list reader can cancel its wait for the gate.
				waiter, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
				defer stop()
				start := time.Now()
				if _, _, err := h.archivedSessions(waiter, mid, rows, h.archiveMark()); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("lock wait: %v", err)
				}
				if time.Since(start) > 500*time.Millisecond {
					t.Fatal("lock ignored reader deadline")
				}
				// Visibility reads do not acquire the mutation gate at all.
				h.agentArchiveChanges(mid)
				if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("store wait: %v", err)
				}
				if _, ok := h.agentArchives.records[runtimeListID(mid, rows[0].SessionID)]; ok {
					t.Fatal("timed-out mutation committed")
				}
			})
		})
	}
}

func TestAgentSessionArchiveHTTPStorageDeadline(t *testing.T) {
	for _, read := range []bool{true, false} {
		ft, _ := archiveTestService(t)
		h := ft.s
		mid := "mac"
		var budget time.Duration
		store := archiveStall(ft.st, read, func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok {
				budget = -1
			} else {
				budget = time.Until(deadline)
			}
			return context.DeadlineExceeded
		})
		h.setStore(func() Store { return store })
		var w *httptest.ResponseRecorder
		if read {
			w = httptest.NewRecorder()
			h.listArchivedSessions(w, httptest.NewRequest("GET", "/api/v1/sessions/archived", nil))
		} else {
			w = archiveRequest(h, mid, "codex-session", roleFull, true)
		}
		if w.Code != 500 || budget <= 0 || budget > agentArchiveTimeout {
			t.Fatalf("read=%v code=%d deadline=%v", read, w.Code, budget)
		}
	}
}

func TestAgentSessionArchiveStoreBecomesReady(t *testing.T) {
	ft, rows := archiveTestService(t)
	key := runtimeListID("mac", rows[0].SessionID)
	persisted := map[string]agentArchive{key: {Session: archiveSnapshot(rows[0]), Archived: true, ChangedAt: time.Now().UTC()}}
	if err := ft.st.PutSetting(t.Context(), agentArchivesKey, persisted); err != nil {
		t.Fatal(err)
	}
	ft.s.setStore(func() Store { return nil })
	if got := ft.s.decorated("mac"); len(got) != len(rows) {
		t.Fatalf("unready store broke normal inventory: %+v", got)
	}
	w := httptest.NewRecorder()
	ft.s.listArchivedSessions(w, httptest.NewRequest("GET", "/api/v1/sessions/archived", nil))
	if w.Code != 500 {
		t.Fatalf("unready store reported an empty success: %d %s", w.Code, w.Body)
	}
	if ft.s.agentArchives.loaded || ft.s.agentArchives.snapshot.Load() != nil {
		t.Fatal("unready store cached an empty archive")
	}
	ft.s.setStore(func() Store { return ft.st })
	if got := archiveRows(t, ft.s); len(got) != 1 || got[0].SessionID != rows[0].SessionID {
		t.Fatalf("late store lost persisted archives: %+v", got)
	}
	if w := archiveRequest(ft.s, "mac", rows[1].SessionID, roleFull, true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	var saved map[string]agentArchive
	if _, err := ft.st.Setting(t.Context(), agentArchivesKey, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || !saved[key].Archived {
		t.Fatalf("later write overwrote existing archives: %+v", saved)
	}
}
