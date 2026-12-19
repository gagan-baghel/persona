package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestCriterionEvidenceRefreshRelaysToManager(t *testing.T) {
	h, manager := handoffBusHub(t)
	mux := http.NewServeMux()
	h.assistantRoutesRelayed(mux)
	const path = "/api/v1/todos/example/evidence/refresh"
	const body = `{"url":"https://github.com/example/demo/pull/12"}`
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	if response.Code != http.StatusOK {
		t.Fatalf("evidence refresh did not reach the manager: %d %s", response.Code, response.Body.String())
	}
	requests, _, _ := manager.took()
	if len(requests) != 1 || requests[0].Method != http.MethodPost || requests[0].Path != path || string(requests[0].Body) != body {
		t.Fatalf("refresh request changed or was not relayed: %+v", requests)
	}
	if scope := extwire.RouteScopes["POST /api/v1/todos/{id}/evidence/refresh"]; scope != "" {
		t.Fatalf("evidence refresh must require full device credentials, got scope %q", scope)
	}
}
