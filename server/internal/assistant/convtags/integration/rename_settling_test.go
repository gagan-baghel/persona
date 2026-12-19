package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// Lose one adapter reply while PostgreSQL is still committing. Forward all other calls,
// including compare-only recovery reads, unchanged to the manager's real repository.
type settlingWrite struct {
	settings.RevisionStore
	database *db.DB
	observer *pgx.Conn
	done     chan error
	armed    bool
	atCommit bool
}

func (s *settlingWrite) CompareSettingsWithPendingAdmissions(ctx context.Context, expected map[string]int64, values map[string]any, edit func([]byte, []byte) ([]byte, []byte, error)) (map[string]int64, bool, error) {
	return s.compare(ctx, values, func() (map[string]int64, bool, error) {
		return s.database.CompareSettingsWithPendingAdmissions(ctx, expected, values, edit)
	})
}

func (s *settlingWrite) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	return s.compare(ctx, values, func() (map[string]int64, bool, error) {
		return s.RevisionStore.CompareSettingsRevisions(ctx, expected, values)
	})
}

func (s *settlingWrite) compare(ctx context.Context, values map[string]any, write func() (map[string]int64, bool, error)) (map[string]int64, bool, error) {
	if len(values) == 0 || !s.armed {
		return write()
	}
	s.armed = false
	go func() {
		_, saved, err := write()
		if err == nil && !saved {
			err = errors.New("test writer lost its comparison")
		}
		s.done <- err
		close(s.done)
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		err := s.observer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
			AND lower(query)='commit' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&s.atCommit)
		if err != nil {
			return nil, false, err
		}
		if s.atCommit {
			return nil, false, io.ErrUnexpectedEOF
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-s.done:
			return nil, false, errors.New("write finished without reaching the deferred trigger")
		case <-tick.C:
		}
	}
}

func TestConversationGroupsReadWhileRenameSettles(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		firstTag, reject         bool
	}{
		{"rename commits", http.MethodPost, g.Rename, renamePlanning, false, false},
		{"rename rolls back", http.MethodPost, g.Rename, renamePlanning, false, true},
		{"first tag commits", http.MethodPut, g.Tags, `{"tags":["keep"]}`, true, false},
		{"first tag rolls back", http.MethodPut, g.Tags, `{"tags":["keep"]}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, observer, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
			st := &settlingWrite{RevisionStore: repositorystore.New(database), database: database, observer: observer, done: make(chan error, 1)}
			var s *assistant.Service
			if tc.firstTag {
				s = mac(t, st, assistant.Settings{ConversationGroups: []w.ConversationGroup{{Tag: "planning", Color: "blue"}}})
			} else {
				s = atomicManager(t, st)
			}
			view(t, s, "").row(t, g.Other) // warm this service before losing the reply
			before := g.ObservedOptionalPair(t, observer)
			if before[0].Rev == 0 || tc.firstTag != (before[1] == (g.Row{})) {
				t.Fatal("unexpected initial rows")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			key, finish := settings.ProfileKey, "RETURN NULL;"
			if tc.firstTag {
				key = convtags.BookKey
			}
			if tc.reject {
				finish = "RAISE EXCEPTION 'fixture rejected commit' USING ERRCODE = '23514';"
			}
			_, err := observer.Exec(ctx, `CREATE FUNCTION hold_write() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN PERFORM pg_advisory_xact_lock(44117); `+finish+` END $$;
				CREATE CONSTRAINT TRIGGER hold_write AFTER INSERT OR UPDATE ON settings DEFERRABLE INITIALLY DEFERRED
				FOR EACH ROW WHEN (NEW.key='`+key+`') EXECUTE FUNCTION hold_write(); SELECT pg_advisory_lock(44117)`)
			if err != nil {
				t.Fatal(err)
			}
			st.armed = true
			defer func() {
				_, _ = observer.Exec(context.Background(), `SELECT pg_advisory_unlock_all()`)
				if !st.armed {
					select {
					case <-st.done:
					case <-ctx.Done():
					}
				}
			}()
			trace := new(g.Trace)
			response := g.HTTP(trace.Context(ctx), s, "full", tc.method, tc.path, tc.body)
			var result struct {
				Code, Delivered string
				Retryable       *bool
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || !st.atCommit || response.Code != http.StatusBadGateway || result.Code != w.CodeAssistantInDoubt || result.Delivered != "unknown" || result.Retryable == nil || *result.Retryable {
				t.Fatalf("at COMMIT=%t; write HTTP %d: %s", st.atCommit, response.Code, response.Body)
			}
			trace.WantEvents(t, 0)
			if g.ObservedOptionalPair(t, observer) != before {
				t.Fatal("observer saw a change before the held COMMIT")
			}
			// Refusing another client's stale list does not resolve the first writer's lost reply.
			stale := g.HTTP(trace.Context(ctx), s, "full", http.MethodPut, g.Groups, `{"conversation_groups":[],"expected_conversation_groups":[]}`)
			if stale.Code != http.StatusConflict {
				t.Fatalf("stale edit during COMMIT: %d %s", stale.Code, stale.Body)
			}
			read, stop := context.WithTimeout(ctx, 3*time.Second)
			pending := g.HTTP(trace.Context(read), s, "full", http.MethodGet, g.Root+"?tag=keep", "")
			if read.Err() != nil {
				t.Error("GET exhausted the request deadline waiting for a still-open COMMIT")
			}
			stop()
			if pending.Code != http.StatusServiceUnavailable {
				t.Errorf("GET while COMMIT was blocked returned HTTP %d, want 503", pending.Code)
			}
			trace.WantEvents(t, 0)
			if _, err := observer.Exec(ctx, `SELECT pg_advisory_unlock(44117)`); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-st.done:
				if tc.reject {
					var pgErr *pgconn.PgError
					if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
						t.Fatalf("deferred constraint: %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("write did not finish after releasing COMMIT")
			}
			after := g.ObservedOptionalPair(t, observer)
			wantGroup, wantTags := "planning", []string{"planning", "keep"}
			switch {
			case tc.reject:
				if after != before {
					t.Fatal("rejected COMMIT changed durable rows")
				}
				if tc.firstTag {
					wantTags = nil
				}
			case tc.firstTag:
				wantTags = []string{"keep"}
				if after[0] != before[0] || after[1].Rev != 1 {
					t.Fatal("first tag did not insert just the new membership")
				}
			default:
				wantGroup, wantTags = "plans", []string{"plans", "keep"}
				if after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 {
					t.Fatal("rename did not commit both rows exactly once")
				}
			}
			v := view(t, s, "")
			tags := v.row(t, g.Other).Tags
			if len(v.Groups) != 1 || v.Groups[0].Tag != wantGroup || (tags == nil) != (wantTags == nil) || tags != nil && !slices.Equal(*tags, wantTags) {
				t.Fatalf("wrong state after settlement: groups=%s tags=%s", g.JSON(t, v.Groups), g.JSON(t, tags))
			}
			if g.ObservedOptionalPair(t, observer) != after {
				t.Fatal("recovery rewrote the database")
			}
		})
	}
}
