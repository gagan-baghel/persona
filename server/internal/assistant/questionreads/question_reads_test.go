package questionreads

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// fakeHost is the read marks' Host in their tests: platformtest's fake base and a fleet of its own, which knows a
// machine by its id and by an id it absorbed.
type fakeHost struct {
	*platformtest.FakeBase
	machines map[string]string // a path's id -> the machine's id
}

var _ Host = (*fakeHost)(nil)

func (h *fakeHost) FleetMachine(id string) (string, bool) {
	m, ok := h.machines[id]
	return m, ok
}

// markStore is a store that keeps the marks, as db.DB's question_reads does.
type markStore struct {
	*platformtest.MemStore
	since time.Time
	ids   map[[2]string][]string
	at    time.Time
}

func (m *markStore) QuestionReads(_ context.Context, machine, session string) (time.Time, []string, error) {
	return m.since, slices.Clone(m.ids[[2]string{machine, session}]), nil
}

func (m *markStore) MarkQuestionsRead(_ context.Context, machine, session string, ids []string, at time.Time) error {
	k := [2]string{machine, session}
	for _, id := range ids {
		if !slices.Contains(m.ids[k], id) {
			m.ids[k] = append(m.ids[k], id)
		}
	}
	m.at = at
	return nil
}

// served is the routes the component bound, on a mux of the test's own (it sets the path's values).
func served(t *testing.T, h *fakeHost) *http.ServeMux {
	t.Helper()
	New(h).Routes()
	want := []string{"GET /api/v1/sessions/{mid}/{sid}/question-reads", "POST /api/v1/sessions/{mid}/{sid}/question-reads"}
	if got := h.Patterns(); !slices.Equal(got, want) {
		t.Fatalf("routes = %q, want %q", got, want)
	}
	mux := http.NewServeMux()
	for _, p := range want {
		mux.HandleFunc(p, h.Route(p))
	}
	return mux
}

func call(mux *http.ServeMux, method, path, body string) (int, string) {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w.Code, w.Body.String()
}

// GET answers when the marks began and the marked questions (an empty list as []), POST adds each mark once under the
// machine's own id, at the bounds a body is still kept and one past them it is refused, and an unknown computer or a
// store without marks answers 404, so the client keeps its own.
func TestRoutesReadAndMarkUnderTheMachinesID(t *testing.T) {
	st := &markStore{MemStore: &platformtest.MemStore{}, since: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), ids: map[[2]string][]string{}}
	h := &fakeHost{FakeBase: platformtest.NewBase(t), machines: map[string]string{"mac": "mac", "old-mac": "mac"}}
	h.SetStore(st)
	mux := served(t, h)
	if code, body := call(mux, http.MethodGet, "/api/v1/sessions/mac/main/question-reads", ""); code != http.StatusOK || body != `{"ids":[],"since":"2026-11-01T09:00:00Z"}`+"\n" {
		t.Fatalf("first read = %d %s", code, body)
	}
	before := time.Now().UTC()
	if code, body := call(mux, http.MethodPost, "/api/v1/sessions/old-mac/main/question-reads", `{"ids":["u1","u2","u1"]}`); code != http.StatusOK || body != `{"ok":true}`+"\n" {
		t.Fatalf("mark = %d %s", code, body)
	}
	if got := st.ids[[2]string{"mac", "main"}]; !slices.Equal(got, []string{"u1", "u2"}) || st.at.Before(before) || st.at.Location() != time.UTC {
		t.Fatalf("kept %v at %v", got, st.at)
	}
	if code, body := call(mux, http.MethodGet, "/api/v1/sessions/mac/main/question-reads", ""); code != http.StatusOK || !strings.HasPrefix(body, `{"ids":["u1","u2"],`) {
		t.Fatalf("read back = %d %s", code, body)
	}

	ids := func(n int, id string) string {
		b, _ := json.Marshal(map[string][]string{"ids": slices.Repeat([]string{id}, n)})
		return string(b)
	}
	atBounds := []string{ids(questionReadsPerPost, "x"), ids(1, strings.Repeat("a", questionReadMaxLen))}
	for _, body := range atBounds {
		if code, _ := call(mux, http.MethodPost, "/api/v1/sessions/mac/main/question-reads", body); code != http.StatusOK {
			t.Fatalf("POST %.40s… = %d, want 200", body, code)
		}
	}
	refused := []string{ids(questionReadsPerPost+1, "x"), ids(1, strings.Repeat("a", questionReadMaxLen+1)), ids(1, ""), `not json`}
	for _, body := range refused {
		if code, _ := call(mux, http.MethodPost, "/api/v1/sessions/mac/main/question-reads", body); code != http.StatusBadRequest {
			t.Fatalf("POST %.40s… = %d, want 400", body, code)
		}
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if code, _ := call(mux, method, "/api/v1/sessions/nowhere/main/question-reads", `{"ids":["u1"]}`); code != http.StatusNotFound {
			t.Fatalf("%s on an unknown computer = %d, want 404", method, code)
		}
	}
	for _, store := range []platform.Store{&platformtest.MemStore{}, nil} {
		h.SetStore(store)
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if code, body := call(mux, method, "/api/v1/sessions/mac/main/question-reads", `{"ids":["u1"]}`); code != http.StatusNotFound || !strings.Contains(body, errNoQuestionReads.Error()) {
				t.Fatalf("%s without marks = %d %s, want 404", method, code, body)
			}
		}
	}
}
