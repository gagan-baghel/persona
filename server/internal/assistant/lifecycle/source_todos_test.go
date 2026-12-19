package lifecycle

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type sourceTestStore struct {
	mu   sync.Mutex
	rows map[string]db.TodoRow
}

func (s *sourceTestStore) Setting(context.Context, string, any) (bool, error) { return false, nil }
func (s *sourceTestStore) CreateSourceTodo(_ context.Context, scope, source, key string, row db.TodoRow) (db.TodoRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := scope + "/" + source + "/" + key
	if old, ok := s.rows[k]; ok {
		return old, false, nil
	}
	s.rows[k] = row
	return row, true, nil
}

func TestSourceTodoHTTPConcurrentReplayAndScopes(t *testing.T) {
	st := &sourceTestStore{rows: map[string]db.TodoRow{}}
	handler := SourceTodoHandler(func() SettingsReader { return st }, func(context.Context, db.TodoRow) error { return nil })
	var wg sync.WaitGroup
	ids := make(chan string, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/from-source", strings.NewReader(`{"source":"connector-A","source_key":"message-42","title":"Follow up"}`))
			req.Header.Set(assistantwire.RoleHeader, "extension")
			req.Header.Set(assistantwire.ExtensionHeader, "extension-A")
			rec := httptest.NewRecorder()
			handler(rec, req)
			if rec.Code != 200 {
				t.Errorf("create: %d %s", rec.Code, rec.Body.String())
				return
			}
			var out assistantwire.SourceTodoReply
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Error(err)
				return
			}
			ids <- string(out.TodoID)
		}()
	}
	wg.Wait()
	close(ids)
	var id string
	for got := range ids {
		if id == "" {
			id = got
		}
		if got != id {
			t.Fatalf("different ids %q %q", id, got)
		}
	}
	if len(st.rows) != 1 {
		t.Fatalf("rows=%d", len(st.rows))
	}
	for _, role := range []string{"owner-answer", "guest", "extension"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/from-source", strings.NewReader(`{"source":"connector-A","source_key":"message-42","title":"Follow up"}`))
		req.Header.Set(assistantwire.RoleHeader, role)
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("role %q: %d", role, rec.Code)
		}
	}
}

func TestSourceTodoValidationAndStoreFailClosed(t *testing.T) {
	for _, body := range []string{
		`{"source":"","source_key":"message-42","title":"Task"}`,
		`{"source":"connector-A","source_key":"","title":"Task"}`,
		`{"source":"connector-A","source_key":"message-42","title":""}`,
		`{"source":"connector-A","source_key":"message-42","title":"Task","owner":"other"}`,
	} {
		rec := httptest.NewRecorder()
		SourceTodoHandler(func() SettingsReader { return nil }, nil)(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if rec.Code != 400 {
			t.Fatalf("invalid input: %d %s", rec.Code, body)
		}
	}
	rec := httptest.NewRecorder()
	SourceTodoHandler(func() SettingsReader { return nil }, nil)(rec, httptest.NewRequest("POST", "/", strings.NewReader(`{"source":"connector-A","source_key":"message-42","title":"Task"}`)))
	if rec.Code != 503 {
		t.Fatalf("missing store: %d", rec.Code)
	}
}

func TestSourceTodoHandlerReadsLateInstalledStore(t *testing.T) {
	var current SettingsReader
	st := &sourceTestStore{rows: map[string]db.TodoRow{}}
	handler := SourceTodoHandler(func() SettingsReader { return current }, func(context.Context, db.TodoRow) error { return nil })
	request := func() int {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("POST", "/", strings.NewReader(`{"source":"connector-A","source_key":"message-42","title":"Follow up"}`)))
		return rec.Code
	}
	if code := request(); code != 503 {
		t.Fatalf("missing store: %d", code)
	}
	current = st
	if code := request(); code != 200 {
		t.Fatalf("late installed store: %d", code)
	}
}
