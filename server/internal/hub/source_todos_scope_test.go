package hub

import (
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

func TestSourceTodoRoutesRequireNamedScopes(t *testing.T) {
	h := newTestHub(t)
	mux := h.routes()
	tokens := extTokensOf(t, h)
	for _, tc := range []struct {
		path, scope string
		grants      []string
	}{
		{"/api/v1/todos/from-source", extension.ScopeTodosWrite, nil},
		{"/api/v1/bots/feishu/todo-confirmations", extension.ScopeDecisionsRaise, []string{extension.ScopeTodosWrite}},
		{"/api/v1/bots/feishu/todo-confirmations", extension.ScopeDecisionsRaise, extension.EveryScope()},
	} {
		token := tokens.issue("source-test", "Source test", tc.grants)
		status, body := call(t, mux, "POST", tc.path, token, `{}`)
		if status != http.StatusForbidden || body["scope"] != tc.scope {
			t.Fatalf("%s: %d %v", tc.path, status, body)
		}
	}
	granted := tokens.issue("source-granted", "Source granted", []string{extension.ScopeTodosWrite, extension.ScopeDecisionsRaise})
	for _, path := range []string{"/api/v1/todos/from-source", "/api/v1/bots/feishu/todo-confirmations"} {
		status, body := call(t, mux, "POST", path, granted, `{}`)
		if status == http.StatusForbidden || status == http.StatusNotFound {
			t.Fatalf("granted route %s: %d %v", path, status, body)
		}
	}
}
