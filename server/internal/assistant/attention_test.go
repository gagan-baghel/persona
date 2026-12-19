//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// attentionCall calls an attention route as role ("" is full) and decodes the answer.
func attentionCall(t *testing.T, s *Service, method, role, body string) (int, map[string]json.RawMessage) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/v1/assistant/attention", strings.NewReader(body))
	if role != "" {
		r.Header.Set(RoleHeader, role)
	}
	s.ServeHTTP(w, r)
	var out map[string]json.RawMessage
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func decodeAttention(t *testing.T, raw json.RawMessage) assistantwire.Attention {
	t.Helper()
	var a assistantwire.Attention
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatalf("attention %s: %v", raw, err)
	}
	return a
}

func TestAttentionRoutes(t *testing.T) {
	ft := newFleetTest(t)
	s := ft.s
	var mu sync.Mutex
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	s.attentionMode().UseModeClock(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })

	code, out := attentionCall(t, s, http.MethodGet, "", "")
	if code != http.StatusOK || decodeAttention(t, out["attention"]).Mode != assistantwire.AttentionNormal {
		t.Fatalf("before any: %d %s", code, out["attention"])
	}
	// Only the user sets it.
	for _, role := range []string{roleExtension, "agent", "scoped"} {
		if code, _ := attentionCall(t, s, http.MethodPut, role, `{"mode":"quiet","minutes":30}`); code != http.StatusForbidden {
			t.Errorf("%s PUT: %d", role, code)
		}
	}
	if code, _ := attentionCall(t, s, http.MethodPut, roleFull, `{"mode":"quiet"}`); code != http.StatusBadRequest {
		t.Errorf("no minutes: %d", code)
	}
	code, out = attentionCall(t, s, http.MethodPut, roleFull, `{"mode":"immersive","minutes":30,"focus":{"machine_id":"mac","session_id":"s1"}}`)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	a := decodeAttention(t, out["attention"])
	if a.Mode != assistantwire.AttentionImmersive || !a.Until.Equal(now.Add(30*time.Minute)) || a.Focus == nil || a.Focus.SessionID != "s1" {
		t.Fatalf("PUT answered %+v", a)
	}
	// The hub is told in the profile.
	if p := ft.f.lastSnapshot().Profile; p == nil || p.Attention == nil || p.Attention.Mode != assistantwire.AttentionImmersive {
		t.Fatalf("profile %+v", p)
	}
	// A client without full access reads the mode, never the focus (the hub keeps extension tokens off this route).
	code, out = attentionCall(t, s, http.MethodGet, roleExtension, "")
	if a := decodeAttention(t, out["attention"]); code != http.StatusOK || a.Mode != assistantwire.AttentionImmersive || a.Focus != nil {
		t.Errorf("extension GET: %d %+v", code, a)
	}
	// Immersive mode counts as the low-distraction switch on, and takes questions as ones that can wait.
	if !s.quietModeOn(context.Background()) || s.attentionNow(context.Background()).Mode != assistantwire.AttentionImmersive {
		t.Error("immersive: switch off or questions not deferred")
	}
	// A question from the session in focus goes at once; one from elsewhere waits.
	task := Todo{ID: "t1", Supervision: &Supervision{Supervisor: "lead"}}
	if s.attentionDefersQuestion(context.Background(), task, "mac", "s1") {
		t.Error("the focused session's question was deferred")
	}
	if !s.attentionDefersQuestion(context.Background(), task, "mac", "s2") {
		t.Error("a question outside the focus was not deferred")
	}
	// A focus on the task's supervising conversation takes its questions from any session; a task with none waits.
	if code, _ := attentionCall(t, s, http.MethodPut, roleFull, `{"mode":"immersive","minutes":30,"focus":{"session_id":"lead"}}`); code != http.StatusOK {
		t.Fatalf("PUT the supervisor in focus: %d", code)
	}
	if s.attentionDefersQuestion(context.Background(), task, "mac", "s2") || !s.attentionDefersQuestion(context.Background(), Todo{ID: "t2"}, "mac", "s2") {
		t.Error("the focused supervisor's task's question was deferred, or one of a task without a supervisor was not")
	}

	// Its time runs out: normal again, by the system, and the profile says nothing of it.
	mu.Lock()
	now = now.Add(31 * time.Minute)
	mu.Unlock()
	if got := s.attentionNow(context.Background()); got.Active() {
		t.Fatalf("after its end: %+v", got)
	}
	if next := s.attentionMode().EndIfDue(context.Background()); !next.IsZero() {
		t.Errorf("next end %v", next)
	}
	if stored := s.attentionMode().StoredMode(context.Background()); stored.Mode != assistantwire.AttentionNormal || stored.SetBy != assistantwire.AttentionBySystem {
		t.Errorf("stored after its end: %+v", stored)
	}
	if p := ft.f.lastSnapshot().Profile; p == nil || p.Attention != nil {
		t.Errorf("profile after its end %+v", p)
	}
	if s.quietModeOn(context.Background()) || s.attentionNow(context.Background()).Mode == assistantwire.AttentionImmersive {
		t.Error("normal again but the switch still reads on")
	}
}

// The mode is never turned on by a store that does not answer, nor by an end that is already past.
func TestAttentionNormalWithoutAStore(t *testing.T) {
	ft := newFleetTestNoStore(t)
	if a := ft.s.attentionNow(context.Background()); a.Active() {
		t.Fatalf("no store: %+v", a)
	}
	if code, _ := attentionCall(t, ft.s, http.MethodPut, roleFull, `{"mode":"quiet","minutes":30}`); code != http.StatusServiceUnavailable {
		t.Errorf("PUT without a store: %d", code)
	}
}
