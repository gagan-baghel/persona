package apierr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A branch's first message that could not start it (node/fork.go, #22976) is a 409 whose sentence, in the request's
// language, says the branch could not be resumed and why (the node's detail), and that nothing was sent: what the
// branch's chat shows under the message, instead of "the computer could not complete this".
func TestForkResumeFailedSaysWhy(t *testing.T) {
	const why = "No conversation found with session ID: 0e000000-0000-4000-8000-0000000000bb"
	data, _ := json.Marshal(map[string]any{"detail": why, "delivered": "none"})
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		rec := httptest.NewRecorder()
		body := call(t, langWriter{rec, lang}, rec, &rpc.Error{Code: proto.CodeForkResumeFailed, Message: "node words", Data: data})
		want := i18n.T(lang, "rpc-errors.fork_resume_failed", i18n.Args{"detail": why})
		if rec.Code != http.StatusConflict || body["error"] != want || body["code"] != proto.CodeForkResumeFailed ||
			!strings.Contains(want, why) || strings.Contains(want, "rpc-errors.") || body["delivered"] != "none" {
			t.Fatalf("%s: %d %v, want %q", lang, rec.Code, body, want)
		}
		if _, ok := body["user_message"]; ok {
			t.Fatalf("%s: a generic computer line covers the reason: %v", lang, body["user_message"])
		}
	}
}
