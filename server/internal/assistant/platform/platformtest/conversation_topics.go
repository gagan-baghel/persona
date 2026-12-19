package platformtest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ReadConversationTopics reads an authoritative topic board through the real root HTTP adapter.
func ReadConversationTopics(t *testing.T, handler http.Handler) assistantwire.ConversationTopicsRead {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/conversations/side-chat/topics", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET topics: %d %s", w.Code, w.Body)
	}
	var read assistantwire.ConversationTopicsRead
	if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	return read
}
