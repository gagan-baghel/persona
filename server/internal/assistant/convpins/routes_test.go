package convpins

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRollingRouteAndAuthority(t *testing.T) {
	legacy := http.NewServeMux()
	legacy.HandleFunc("POST /api/v1/assistant/directions/{id}/end", func(http.ResponseWriter, *http.Request) { t.Fatal("a stale conversion reached legacy end") })
	answer := httptest.NewRecorder()
	legacy.ServeHTTP(answer, httptest.NewRequest("POST", "/api/v1/assistant/directions/chat/end-and-pin", nil))
	if answer.Code != 404 {
		t.Fatal(answer.Code)
	}
	mux := http.NewServeMux()
	Register(func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, handler) }, "assistant", func(id string) bool { return id == "chat" }, func(context.Context, Command) (assistantwire.ConversationPinReceipt, error) {
		t.Fatal("unauthorized edit")
		return assistantwire.ConversationPinReceipt{}, nil
	})
	for _, pattern := range []string{assistantwire.RoutePinConversation, assistantwire.RouteUnpinConversation, assistantwire.RouteEndAndPinDirection} {
		method, path, _ := strings.Cut(pattern, " ")
		for _, test := range []struct {
			role, extension, manager, query string
			status                          int
		}{{"answer", "", "assistant", "", 403}, {"full", "extension", "assistant", "", 403}, {"full", "", "other", "", 404}, {"full", "", "assistant", "?space=work", 404}} {
			req := httptest.NewRequest(method, strings.Replace(path, "{id}", "chat", 1)+test.query, nil)
			req.Header.Set(assistantwire.RoleHeader, test.role)
			req.Header.Set(assistantwire.ManagerHeader, test.manager)
			req.Header.Set(assistantwire.ExtensionHeader, test.extension)
			answer := httptest.NewRecorder()
			mux.ServeHTTP(answer, req)
			if answer.Code != test.status {
				t.Fatalf("%s %+v: %d", pattern, test, answer.Code)
			}
		}
	}
}
