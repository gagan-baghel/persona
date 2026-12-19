package node

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestWebBundleReviewNodeDoesNotExposeOrResumeItsSession(t *testing.T) {
	n := &Node{}
	id := "77656272-6576-4a00-8000-000000000000"
	arg := func(key string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{%q:%q,"text":"hello"}`, key, id))
	}
	for _, c := range []struct{ method, key string }{
		{"assistant.send", "session_id"}, {"assistant.send", "new_session_id"},
		{"session.send", "session_id"}, {"session.start", "resume_session_id"},
	} {
		if _, err := n.handleMethod(context.Background(), c.method, arg(c.key)); err != errWebBundleReviewSession {
			t.Fatalf("%s with %s: %v", c.method, c.key, err)
		}
	}
}
