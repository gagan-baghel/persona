package reworkescalation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type httpStore struct{ raw json.RawMessage }

func (s *httpStore) Setting(_ context.Context, _ string, out any) (bool, error) {
	if s.raw == nil {
		return false, nil
	}
	if p, ok := out.(*json.RawMessage); ok {
		*p = s.raw
	}
	return true, nil
}
func (s *httpStore) PutSetting(_ context.Context, _ string, v any) error {
	b, _ := json.Marshal(v)
	s.raw = b
	return nil
}

func TestHTTPGetEmptyDocumentIsOffDefault(t *testing.T) {
	st := &httpStore{}
	req := httptest.NewRequest(http.MethodGet, Route, nil)
	w := httptest.NewRecorder()
	GetHandler(st).ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("empty get: %d %q", w.Code, w.Body.String())
	}
}

func TestHTTPPutValidatesAndStores(t *testing.T) {
	st := &httpStore{}
	body := `{"enabled":true,"ladders":{"deep":["retry","next","stay"]}}`
	req := httptest.NewRequest(http.MethodPut, Route, strings.NewReader(body))
	w := httptest.NewRecorder()
	PutHandler(st).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(string(st.raw), `"enabled":true`) {
		t.Fatalf("stored %s", st.raw)
	}
}

func TestHTTPPutRejectsUnknownAction(t *testing.T) {
	st := &httpStore{}
	req := httptest.NewRequest(http.MethodPut, Route, strings.NewReader(`{"enabled":true,"ladders":{"deep":["bogus"]}}`))
	w := httptest.NewRecorder()
	PutHandler(st).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || st.raw != nil {
		t.Fatalf("bad action: code=%d stored=%v body=%s", w.Code, st.raw, w.Body.String())
	}
}

func TestHTTPRejectsAnswerOnlyRole(t *testing.T) {
	st := &httpStore{}
	req := httptest.NewRequest(http.MethodGet, Route, nil)
	req.Header.Set("X-Persona-Role", "answer")
	w := httptest.NewRecorder()
	GetHandler(st).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("answer-only get code=%d", w.Code)
	}
}
