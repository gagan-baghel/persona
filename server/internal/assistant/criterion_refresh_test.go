//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCriterionRefreshIsBoundToTaskAndRole(t *testing.T) {
	s, _, task := newSupervisedService(t)
	task = seedCriterionEvidence(t, s, task)
	forge := &statusForge{status: TodoPRStatus{State: "merged", HeadOID: "merged-head"}}
	s.deploy.forge = forge
	for _, tc := range []struct {
		url, role string
		want      int
	}{
		{"https://github.com/example/demo/pull/12", "readonly", http.StatusForbidden},
		{"https://github.com/example/unrelated/pull/99", "", http.StatusBadRequest},
		{"https://github.com/example/demo/pull/12", "", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+task.ID+"/evidence/refresh", strings.NewReader(`{"url":"`+tc.url+`"}`))
		if tc.role != "" {
			req.Header.Set(RoleHeader, tc.role)
		}
		response := httptest.NewRecorder()
		s.ServeHTTP(response, req)
		if response.Code != tc.want {
			t.Fatalf("role=%s url=%s: %d %s", tc.role, tc.url, response.Code, response.Body.String())
		}
	}
	if forge.statusCalls != 1 {
		t.Fatalf("unbound requests contacted forge: %d", forge.statusCalls)
	}
	got := formatTodo(todoNow(s, task.ID)).Supervision.Criteria[0]
	if got.State != "met" || got.Artifacts[0].Stale {
		t.Fatalf("refresh failed to restore merged proof: %+v", got)
	}
}

func TestCriterionRefreshRetriesProviderFailureWithoutChangingClaim(t *testing.T) {
	s, _, task := newSupervisedService(t)
	task = seedCriterionEvidence(t, s, task)
	forge := &statusForge{status: TodoPRStatus{State: "merged", HeadOID: "merged-head"}, statusErr: errors.New("private provider detail")}
	s.deploy.forge = forge
	for _, want := range []int{http.StatusBadGateway, http.StatusOK} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+task.ID+"/evidence/refresh", strings.NewReader(`{"url":"https://github.com/example/demo/pull/12"}`))
		response := httptest.NewRecorder()
		s.ServeHTTP(response, req)
		if response.Code != want || strings.Contains(response.Body.String(), "private provider detail") {
			t.Fatalf("refresh: %d %s", response.Code, response.Body.String())
		}
		if todoNow(s, task.ID).Supervision.Criteria[0].Artifacts[0].HeadOid != "old-head" {
			t.Fatal("refresh rewrote checked claim")
		}
		forge.statusErr = nil
	}
	if forge.statusCalls != 2 {
		t.Fatalf("retry not attempted: %d", forge.statusCalls)
	}
}
