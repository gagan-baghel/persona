//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"net/http"
	"testing"
)

func TestReadableWorkRowsSettings(t *testing.T) {
	s, _, _ := briefService(t, "Work row typography")
	manager := s.managerIdentity()
	check := func(want bool) {
		t.Helper()
		w, state := permissionSettingsRequest(t, s, "GET", "/api/v1/assistant", manager, "full", "")
		if w.Code != http.StatusOK || state.ReadableWorkRows != want {
			t.Fatalf("GET returned %d and readable_work_rows=%t, want %t", w.Code, state.ReadableWorkRows, want)
		}
	}
	put := func(target, body string, want int) {
		t.Helper()
		w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", target, "full", body)
		if w.Code != want {
			t.Fatalf("PUT %s returned %d, want %d", body, w.Code, want)
		}
	}
	check(false)
	put("", `{"readable_work_rows":true}`, http.StatusBadRequest)
	put(manager, `{"readable_work_rows":true,"expected_readable_work_rows":false}`, http.StatusOK)
	put(manager, `{"readable_work_rows":false,"expected_readable_work_rows":false}`, http.StatusConflict)
	check(true)
	put(manager, `{"readable_work_rows":false,"expected_readable_work_rows":true}`, http.StatusOK)
	check(false)
}
