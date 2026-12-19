package recording

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRoleHeaderRejectsMultiValueAndMalformedHeaders(t *testing.T) {
	s := newCore(t, newFakeHub().withMachine())

	send := func(method, path, body string, roles []string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for _, v := range roles {
			req.Header.Add(assistantwire.RoleHeader, v)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}

	// 1. fullRole-gated routes (meetingCaller) reject multi-value, blank, case-mismatched, comma-joined, and non-full headers.
	rejectedFull := []struct {
		name  string
		roles []string
	}{
		{"empty_then_readonly", []string{"", "readonly"}},
		{"empty_then_extension", []string{"", "extension"}},
		{"full_then_readonly", []string{"full", "readonly"}},
		{"full_then_extension", []string{"full", "extension"}},
		{"readonly_then_full", []string{"readonly", "full"}},
		{"extension_then_full", []string{"extension", "full"}},
		{"duplicate_full", []string{"full", "full"}},
		{"duplicate_empty", []string{"", ""}},
		{"single_empty", []string{""}},
		{"single_whitespace", []string{"   "}},
		{"comma_joined", []string{"full, readonly"}},
		{"uppercase_full", []string{"FULL"}},
		{"mixed_case_full", []string{"Full"}},
		{"restricted_extension", []string{"extension"}},
		{"restricted_answer", []string{"answer"}},
		{"restricted_readonly", []string{"readonly"}},
	}

	meetingPaths := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/recordings/" + earlier + "/live", ""},
		{http.MethodPost, "/api/v1/recordings/" + earlier + "/live", `{"from":0,"segments":[]}`},
		{http.MethodPost, "/api/v1/recordings/" + earlier + "/stop", `{}`},
		{http.MethodPut, "/api/v1/recordings/" + earlier + "/attendance", `{"attendance":"participant"}`},
	}

	for _, tc := range rejectedFull {
		t.Run("fullRole/reject/"+tc.name, func(t *testing.T) {
			for _, mp := range meetingPaths {
				rec := send(mp.method, mp.path, mp.body, tc.roles)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s roles=%q: status=%d body=%s, want 403", mp.method, mp.path, tc.roles, rec.Code, rec.Body.String())
				}
			}
		})
	}

	// Missing header, single "full", and trimmed " full " pass fullRole (reaching the 404 lookup for an unknown recording).
	for _, tc := range []struct {
		name  string
		roles []string
	}{
		{"missing", nil},
		{"full", []string{"full"}},
		{"trimmed_full", []string{" full\t"}},
	} {
		t.Run("fullRole/allow/"+tc.name, func(t *testing.T) {
			rec := send(http.MethodGet, "/api/v1/recordings/"+earlier+"/live", "", tc.roles)
			if rec.Code == http.StatusForbidden {
				t.Fatalf("GET live roles=%q unexpectedly forbidden: %d %s", tc.roles, rec.Code, rec.Body.String())
			}
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET live roles=%q: status=%d body=%s, want 404 after passing auth", tc.roles, rec.Code, rec.Body.String())
			}
		})
	}

	// 2. todoWriter-gated route (POST /minutes/todos) rejects multi-value, blank, case-mismatched, comma-joined, and restricted roles.
	rejectedTodoWriter := []struct {
		name  string
		roles []string
	}{
		{"empty_then_readonly", []string{"", "readonly"}},
		{"full_then_readonly", []string{"full", "readonly"}},
		{"extension_then_readonly", []string{"extension", "readonly"}},
		{"extension_then_answer", []string{"extension", "answer"}},
		{"readonly_then_extension", []string{"readonly", "extension"}},
		{"duplicate_extension", []string{"extension", "extension"}},
		{"duplicate_full", []string{"full", "full"}},
		{"duplicate_empty", []string{"", ""}},
		{"single_empty", []string{""}},
		{"single_whitespace", []string{"   "}},
		{"comma_joined_extension", []string{"extension, readonly"}},
		{"comma_joined_full", []string{"full, readonly"}},
		{"uppercase_extension", []string{"EXTENSION"}},
		{"mixed_case_extension", []string{"Extension"}},
		{"uppercase_full", []string{"FULL"}},
		{"restricted_answer", []string{"answer"}},
		{"restricted_readonly", []string{"readonly"}},
	}

	todosPath := "/api/v1/recordings/" + earlier + "/minutes/todos"
	for _, tc := range rejectedTodoWriter {
		t.Run("todoWriter/reject/"+tc.name, func(t *testing.T) {
			rec := send(http.MethodPost, todosPath, `{"version":1,"actions":["a1"]}`, tc.roles)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("POST minutes/todos roles=%q: status=%d body=%s, want 403", tc.roles, rec.Code, rec.Body.String())
			}
		})
	}

	// Valid missing, single "full", and single "extension" (including trimmed) pass todoWriter (reaching 400 on empty actions).
	for _, tc := range []struct {
		name  string
		roles []string
	}{
		{"missing", nil},
		{"full", []string{"full"}},
		{"trimmed_full", []string{" full "}},
		{"extension", []string{"extension"}},
		{"trimmed_extension", []string{"\textension "}},
	} {
		t.Run("todoWriter/allow/"+tc.name, func(t *testing.T) {
			rec := send(http.MethodPost, todosPath, `{"version":1,"actions":[]}`, tc.roles)
			if rec.Code == http.StatusForbidden {
				t.Fatalf("POST minutes/todos roles=%q unexpectedly forbidden: %d %s", tc.roles, rec.Code, rec.Body.String())
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("POST minutes/todos roles=%q: status=%d body=%s, want 400 after passing auth", tc.roles, rec.Code, rec.Body.String())
			}
		})
	}
}
