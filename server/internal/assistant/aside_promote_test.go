//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAsidePromotionOwnerOnlyAndNodeFailure(t *testing.T) {
	s, f := asideService(t)
	calls := 0
	f.answerNode("assistant.aside_promote", func(_ string, _ json.RawMessage) (any, error) {
		calls++
		return nil, errors.New("node has not been updated")
	})
	request := func(role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/side1/aside/promote", nil)
		r.Header.Set(RoleHeader, role)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := request("extension"); w.Code != http.StatusForbidden {
		t.Fatalf("scoped role accepted: %d %s", w.Code, w.Body.String())
	}
	if calls != 0 {
		t.Fatal("scoped request reached the node")
	}
	if w := request("full"); w.Code == http.StatusOK {
		t.Fatal("node failure was accepted")
	}
	if !s.isAside(t.Context(), "side1") {
		t.Fatal("node failure changed side permissions")
	}
	f.answerNode("assistant.aside_promote", func(_ string, raw json.RawMessage) (any, error) {
		var p map[string]string
		_ = json.Unmarshal(raw, &p)
		if p["session_id"] != "side1" {
			t.Fatalf("wrong session: %v", p)
		}
		return map[string]string{"session_id": "side1"}, nil
	})
	if w := request("full"); w.Code != http.StatusOK {
		t.Fatalf("owner promotion: %d %s", w.Code, w.Body.String())
	}
	if s.isAside(t.Context(), "side1") {
		t.Fatal("promoted conversation still has an aside origin")
	}
	if w := request("full"); w.Code != http.StatusOK {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
}
