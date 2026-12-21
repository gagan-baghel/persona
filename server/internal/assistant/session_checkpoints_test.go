package assistant

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The checkpoint list is a full device's read: an answer-only device or an extension's token never reaches the node.
func TestSessionCheckpointsNeedsAFullDevice(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	for _, role := range []string{roleAnswer, roleExtension, "readonly"} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/mac/s1/checkpoints", nil)
		r.SetPathValue("mid", "mac")
		r.SetPathValue("sid", "s1")
		r.Header.Set(RoleHeader, role)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", role, w.Code)
		}
	}
	// A full device is let through to the node call (no fleet is installed here, so it answers from there); the
	// point is that it is not refused for its role.
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/mac/s1/checkpoints", nil)
	r.SetPathValue("mid", "mac")
	r.SetPathValue("sid", "s1")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code == http.StatusForbidden {
		t.Fatalf("a full device was refused: %s", w.Body.String())
	}
}
