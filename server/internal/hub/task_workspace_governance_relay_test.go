package hub

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTaskWorkspaceGovernanceRelayed(t *testing.T) {
	h := newTestHub(t)
	manager := connectAssistant(t, h)
	const prefix = assistantwire.TaskWorkspacePath
	if !slices.Contains(manager.svc.Routes(), "GET "+prefix+"/decisions/groups") {
		t.Skip("task-workspace is excluded from this build")
	}
	task := plainTodo(t, h, "Publish the package")
	for _, tc := range []struct{ method, path, body, contains string }{
		{http.MethodGet, "/decisions/groups", "", `"total_pending":0`},
		{http.MethodPost, "/decisions/batch?manager=assistant", fmt.Sprintf(`{"items":[{"task_id":%q,"option":"Wait","expected_ask_id":"decision@2026-11-26T10:01:00Z","expected_asked_at":"2026-11-26T10:01:00Z"}]}`, task.ID), `"code":"ask_stale"`},
		{http.MethodPost, "/reorganize?manager=assistant", fmt.Sprintf(`{"ids":[%q],"direction_id":""}`, task.ID), fmt.Sprintf(`"updated":[{"id":%q`, task.ID)},
		{http.MethodPost, "/retitle?manager=assistant&dry_run=1", "", `"dry_run":true`},
		{http.MethodGet, "/tasks/" + task.ID + "/trace", "", `"kind":"created"`},
	} {
		w := hubCall(h, tc.method, prefix+tc.path, tc.body)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("hub %s %s = %d %s, want 200 with %s", tc.method, tc.path, w.Code, w.Body, tc.contains)
		}
	}
}
