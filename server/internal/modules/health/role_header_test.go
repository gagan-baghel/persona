package health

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

type roleHeaderArchiveStore struct {
	*intakeTestStore
	amu         sync.Mutex
	archiveHits int
}

func (s *roleHeaderArchiveStore) bumpArchive() {
	s.amu.Lock()
	s.archiveHits++
	s.amu.Unlock()
}

func (s *roleHeaderArchiveStore) archiveCount() int {
	s.amu.Lock()
	defer s.amu.Unlock()
	return s.archiveHits
}

func (s *roleHeaderArchiveStore) HealthArchiveWrite(context.Context, assistantwire.HealthArchiveBatch, time.Time) (assistantwire.HealthArchiveBatchResult, error) {
	s.bumpArchive()
	return assistantwire.HealthArchiveBatchResult{Inserted: 1}, nil
}

func (s *roleHeaderArchiveStore) HealthArchiveBatchStatus(context.Context, assistantwire.HealthArchiveBatchID) (assistantwire.HealthArchiveBatchStatus, bool, error) {
	s.bumpArchive()
	return assistantwire.HealthArchiveBatchStatus{
		HealthArchiveBatchResult: assistantwire.HealthArchiveBatchResult{Batch: "b1", Inserted: 1},
	}, true, nil
}

func (s *roleHeaderArchiveStore) HealthArchiveChanges(context.Context, assistantwire.HealthArchiveSeq, int, []assistantwire.HealthArchiveSampleType) (assistantwire.HealthArchiveChanges, error) {
	s.bumpArchive()
	return assistantwire.HealthArchiveChanges{Next: "0"}, nil
}

func (s *roleHeaderArchiveStore) HealthArchiveSamples(context.Context, assistantwire.HealthArchiveSampleQuery) (assistantwire.HealthArchiveSamplePage, error) {
	s.bumpArchive()
	return assistantwire.HealthArchiveSamplePage{HighWater: "0"}, nil
}

func (s *roleHeaderArchiveStore) HealthArchiveStatus(context.Context) (assistantwire.HealthArchiveStatus, error) {
	s.bumpArchive()
	return assistantwire.HealthArchiveStatus{}, nil
}

func sendWithRoles(s *Service, method, path, body string, roles []string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for _, v := range roles {
		req.Header.Add(assistantwire.RoleHeader, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestArchiveRoleHeaderRejectsMultiValueAndMalformedHeaders(t *testing.T) {
	st := &roleHeaderArchiveStore{intakeTestStore: &intakeTestStore{}}
	svc := newServiceOn(t, newFakeHub(), st)

	// Archive read routes permit missing header or a single "full", "scoped", or "extension" role.
	readRoutes := []string{
		"/api/v1/assistant/health/archive/settings",
		"/api/v1/assistant/health/archive/status",
		"/api/v1/assistant/health/archive/changes",
		"/api/v1/assistant/health/archive/samples?type=oxygen_saturation",
		"/api/v1/assistant/health/archive/batches/b1",
	}

	rejectedReaderHeaders := []struct {
		name  string
		roles []string
	}{
		{"empty_then_readonly", []string{"", "readonly"}},
		{"empty_then_answer", []string{"", "answer"}},
		{"full_then_readonly", []string{"full", "readonly"}},
		{"scoped_then_readonly", []string{"scoped", "readonly"}},
		{"scoped_then_answer", []string{"scoped", "answer"}},
		{"extension_then_readonly", []string{"extension", "readonly"}},
		{"extension_then_answer", []string{"extension", "answer"}},
		{"readonly_then_full", []string{"readonly", "full"}},
		{"readonly_then_scoped", []string{"readonly", "scoped"}},
		{"duplicate_full", []string{"full", "full"}},
		{"duplicate_scoped", []string{"scoped", "scoped"}},
		{"duplicate_extension", []string{"extension", "extension"}},
		{"duplicate_empty", []string{"", ""}},
		{"single_empty", []string{""}},
		{"single_whitespace", []string{"  \t "}},
		{"comma_joined_full", []string{"full, readonly"}},
		{"comma_joined_scoped", []string{"scoped, readonly"}},
		{"comma_joined_extension", []string{"extension, answer"}},
		{"uppercase_full", []string{"FULL"}},
		{"mixed_case_scoped", []string{"Scoped"}},
		{"uppercase_extension", []string{"EXTENSION"}},
		{"restricted_readonly", []string{"readonly"}},
		{"restricted_answer", []string{"answer"}},
		{"restricted_unknown", []string{"assistant"}},
	}

	for _, path := range readRoutes {
		for _, tc := range rejectedReaderHeaders {
			t.Run("read/"+tc.name, func(t *testing.T) {
				rec := sendWithRoles(svc, http.MethodGet, path, "", tc.roles)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("GET %s roles=%q: status=%d body=%s, want 403", path, tc.roles, rec.Code, rec.Body.String())
				}
				var payload struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.Code != "permission_denied" {
					t.Fatalf("GET %s roles=%q: body=%s, want permission_denied", path, tc.roles, rec.Body.String())
				}
			})
		}
	}
	if got := st.archiveCount(); got != 0 {
		t.Fatalf("rejected archive reads hit store %d times, want 0", got)
	}

	// Archive write routes permit only missing header or a single "full" role.
	for _, roles := range [][]string{
		{"", "readonly"},
		{"full", "readonly"},
		{"full", "full"},
		{"readonly", "full"},
		{""},
		{"   "},
		{"FULL"},
		{"full, readonly"},
		{"scoped"},
		{"extension"},
		{"answer"},
	} {
		rec := sendWithRoles(svc, http.MethodPut, "/api/v1/assistant/health/archive/settings", `{"enabled":true,"revision":0}`, roles)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("PUT archive settings roles=%q: status=%d body=%s, want 403", roles, rec.Code, rec.Body.String())
		}
		rec = sendWithRoles(svc, http.MethodPost, "/api/v1/assistant/health/archive/batches", `{}`, roles)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("POST archive batches roles=%q: status=%d body=%s, want 403", roles, rec.Code, rec.Body.String())
		}
	}
	if st.putCount() != 0 {
		t.Fatalf("rejected archive writes mutated settings %d times, want 0", st.putCount())
	}

	// Valid single-value readers and missing header continue to work.
	for _, tc := range []struct {
		name  string
		roles []string
	}{
		{"missing", nil},
		{"full", []string{"full"}},
		{"trimmed_full", []string{" full "}},
		{"scoped", []string{"scoped"}},
		{"trimmed_scoped", []string{"\tscoped "}},
		{"extension", []string{"extension"}},
		{"trimmed_extension", []string{" extension "}},
	} {
		t.Run("read_allow/"+tc.name, func(t *testing.T) {
			for _, path := range readRoutes {
				rec := sendWithRoles(svc, http.MethodGet, path, "", tc.roles)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s roles=%q: status=%d body=%s, want 200", path, tc.roles, rec.Code, rec.Body.String())
				}
			}
		})
	}

	// Valid full / missing writers continue to work.
	for _, tc := range []struct {
		name  string
		roles []string
		body  string
	}{
		{"missing", nil, `{"enabled":true,"revision":0}`},
		{"trimmed_full", []string{" full "}, `{"enabled":false,"revision":1}`},
		{"full", []string{"full"}, `{"enabled":true,"revision":2}`},
	} {
		rec := sendWithRoles(svc, http.MethodPut, "/api/v1/assistant/health/archive/settings", tc.body, tc.roles)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT archive settings (%s) roles=%q: status=%d body=%s, want 200", tc.name, tc.roles, rec.Code, rec.Body.String())
		}
	}
}

func TestIntakeRoleHeaderRejectsMultiValueAndMalformedHeaders(t *testing.T) {
	st := &intakeTestStore{}
	svc := newServiceOn(t, newFakeHub(), st)

	const validEntry = `{"id":"11111111-1111-4111-8111-111111111111","kind":"water","amount":250}`

	// Watch-accessible intake routes (GET/POST /intake) allow missing, single "full", or single "answer".
	rejectedWatchHeaders := []struct {
		name  string
		roles []string
	}{
		{"empty_then_readonly", []string{"", "readonly"}},
		{"empty_then_answer", []string{"", "answer"}},
		{"full_then_readonly", []string{"full", "readonly"}},
		{"full_then_answer", []string{"full", "answer"}},
		{"answer_then_readonly", []string{"answer", "readonly"}},
		{"answer_then_extension", []string{"answer", "extension"}},
		{"answer_then_full", []string{"answer", "full"}},
		{"readonly_then_answer", []string{"readonly", "answer"}},
		{"readonly_then_full", []string{"readonly", "full"}},
		{"duplicate_answer", []string{"answer", "answer"}},
		{"duplicate_full", []string{"full", "full"}},
		{"duplicate_empty", []string{"", ""}},
		{"single_empty", []string{""}},
		{"single_whitespace", []string{"   "}},
		{"comma_joined_answer", []string{"answer, readonly"}},
		{"comma_joined_full", []string{"full, readonly"}},
		{"uppercase_answer", []string{"ANSWER"}},
		{"mixed_case_answer", []string{"Answer"}},
		{"uppercase_full", []string{"FULL"}},
		{"restricted_readonly", []string{"readonly"}},
		{"restricted_scoped", []string{"scoped"}},
		{"restricted_extension", []string{"extension"}},
		{"restricted_assistant", []string{"assistant"}},
	}

	for _, tc := range rejectedWatchHeaders {
		t.Run("watch_routes/reject/"+tc.name, func(t *testing.T) {
			if rec := sendWithRoles(svc, http.MethodGet, "/api/v1/assistant/health/intake", "", tc.roles); rec.Code != http.StatusForbidden {
				t.Fatalf("GET intake roles=%q: status=%d body=%s, want 403", tc.roles, rec.Code, rec.Body.String())
			}
			if rec := sendWithRoles(svc, http.MethodPost, "/api/v1/assistant/health/intake", validEntry, tc.roles); rec.Code != http.StatusForbidden {
				t.Fatalf("POST intake roles=%q: status=%d body=%s, want 403", tc.roles, rec.Code, rec.Body.String())
			}
		})
	}
	if len(st.rows) != 0 {
		t.Fatalf("rejected POST intake wrote %d rows, want 0", len(st.rows))
	}

	// Non-watch intake routes (e.g. changes, items) reject single "answer" as well as multi-value headers.
	for _, roles := range [][]string{
		{"answer"},
		{" answer "},
		{"answer", "full"},
		{"full", "answer"},
		{"", "answer"},
		{""},
		{"FULL"},
	} {
		if rec := sendWithRoles(svc, http.MethodGet, "/api/v1/assistant/health/intake/changes", "", roles); rec.Code != http.StatusForbidden {
			t.Fatalf("GET intake/changes roles=%q: status=%d body=%s, want 403", roles, rec.Code, rec.Body.String())
		}
		if rec := sendWithRoles(svc, http.MethodGet, "/api/v1/assistant/health/items", "", roles); rec.Code != http.StatusForbidden {
			t.Fatalf("GET health/items roles=%q: status=%d body=%s, want 403", roles, rec.Code, rec.Body.String())
		}
	}

	// Valid single-value ("full", "answer", trimmed) and missing header keep working on watch-accessible routes.
	for _, tc := range []struct {
		name  string
		roles []string
	}{
		{"missing", nil},
		{"full", []string{"full"}},
		{"trimmed_full", []string{" full "}},
		{"answer", []string{"answer"}},
		{"trimmed_answer", []string{"\tanswer "}},
	} {
		t.Run("watch_routes/allow/"+tc.name, func(t *testing.T) {
			if rec := sendWithRoles(svc, http.MethodGet, "/api/v1/assistant/health/intake", "", tc.roles); rec.Code != http.StatusOK {
				t.Fatalf("GET intake roles=%q: status=%d body=%s, want 200", tc.roles, rec.Code, rec.Body.String())
			}
			if rec := sendWithRoles(svc, http.MethodPost, "/api/v1/assistant/health/intake", validEntry, tc.roles); rec.Code != http.StatusOK {
				t.Fatalf("POST intake roles=%q: status=%d body=%s, want 200", tc.roles, rec.Code, rec.Body.String())
			}
		})
	}

	// Valid single-value "full" / trimmed "full" / missing header keep working on non-watch routes.
	for _, roles := range [][]string{nil, {"full"}, {" full "}} {
		if rec := sendWithRoles(svc, http.MethodGet, "/api/v1/assistant/health/intake/changes", "", roles); rec.Code != http.StatusOK {
			t.Fatalf("GET intake/changes roles=%q: status=%d body=%s, want 200", roles, rec.Code, rec.Body.String())
		}
	}
}
