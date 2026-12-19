package apierr

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The home space's refusals (node/panes_home.go, #24420), a home terminal asked of a computer whose engine keeps none
// and a rename of the home space, are worded in the reader's language by their code; a request without a language
// keeps the node's words.
func TestHomeSpaceRefusalsSpeakTheClientsLanguage(t *testing.T) {
	const words = "node words"
	for _, code := range []string{"home_space_unavailable", "home_space_rename"} {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			rec := httptest.NewRecorder()
			body := call(t, langWriter{rec, lang}, rec, &rpc.Error{Code: code, Message: words})
			want := i18n.T(lang, "rpc-errors."+code)
			if want == "rpc-errors."+code || body["error"] != want {
				t.Errorf("%s %s: error %q, want %q", code, lang, body["error"], want)
			}
			if rec.Code != http.StatusConflict || body["code"] != code {
				t.Errorf("%s %s: %d %v", code, lang, rec.Code, body)
			}
		}
		rec := httptest.NewRecorder()
		if body := call(t, rec, rec, &rpc.Error{Code: code, Message: words}); body["error"] != words {
			t.Errorf("%s without a language: %v", code, body)
		}
	}
}
