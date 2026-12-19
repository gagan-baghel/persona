package apierr

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyNotLoggedInLocalizedAndCoded(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		on := Sentence(lang, proto.CodeAgyNotLoggedIn, map[string]any{"machine_name": "Studio", "launcher": "agy@work"})
		here := Sentence(lang, proto.CodeAgyNotLoggedIn, map[string]any{"launcher": "agy@work"})
		fallback := Sentence(lang, proto.CodeAgyNotLoggedIn, nil)
		for _, text := range []string{on, here, fallback} {
			if text == "" || strings.HasPrefix(text, "apierr-apierr.") {
				t.Fatalf("%s unresolved Sentence: %q", lang, text)
			}
			for _, leak := range []string{".gemini", "antigravity-oauth-token", "unified-session"} {
				if strings.Contains(text, leak) {
					t.Fatalf("%s Sentence leaked %q: %q", lang, leak, text)
				}
			}
		}
		if !strings.Contains(on, "Studio") || !strings.Contains(on, "agy@work") {
			t.Fatalf("%s on-machine sentence missing machine or launcher: %q", lang, on)
		}
		if !strings.Contains(here, "agy@work") {
			t.Fatalf("%s local sentence missing launcher: %q", lang, here)
		}
		if !strings.Contains(fallback, "Antigravity") {
			t.Fatalf("%s fallback sentence missing Antigravity: %q", lang, fallback)
		}

		body := LocalizedBody(http.StatusConflict, proto.CodeAgyNotLoggedIn, errors.New("raw"), lang)
		if body["error"] != i18n.T(lang, "rpc-errors.agy_not_logged_in") {
			t.Fatalf("%s LocalizedBody error = %q, want %q", lang, body["error"], i18n.T(lang, "rpc-errors.agy_not_logged_in"))
		}
		if body["delivered"] != "none" || body["retryable"] != false {
			t.Fatalf("%s LocalizedBody flags = (%v, %v), want (none, false)", lang, body["delivered"], body["retryable"])
		}
	}

	refusal := &rpc.Error{
		Code:    proto.CodeAgyNotLoggedIn,
		Message: `Antigravity launcher "agy@work" is not signed in`,
		Data:    json.RawMessage(`{"delivered":"none","retryable":false,"launcher":"agy@work"}`),
	}
	rec := httptest.NewRecorder()
	Call(WithMachine(langWriter{rec, i18n.En}, "Studio"), OnMachine(refusal, "Studio"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("Call status = %d, want 409", rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal Call body: %v", err)
	}
	want := Sentence(i18n.En, proto.CodeAgyNotLoggedIn, map[string]any{"machine_name": "Studio", "launcher": "agy@work"})
	if out["code"] != proto.CodeAgyNotLoggedIn || out["error"] != want || out["delivered"] != "none" || out["retryable"] != false || out["launcher"] != "agy@work" {
		t.Fatalf("Call body = %v, want code=%s delivered=none retryable=false launcher=agy@work error=%q", out, proto.CodeAgyNotLoggedIn, want)
	}
}

func TestLegacyAgyRefusalKeepsCodeAndDropsProviderDetails(t *testing.T) {
	for _, delivered := range []string{"", "unknown", "yes"} {
		re := &rpc.Error{
			Code: "auth_required", Message: "private-value",
			Data: json.RawMessage(`{"launcher":"/private-value","secret":"private-value","delivered":"` + delivered + `"}`),
		}
		rec := httptest.NewRecorder()
		Call(langWriter{rec, i18n.En}, re)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusConflict || out["code"] != re.Code || out["retryable"] != false ||
			out["error"] != Sentence(i18n.En, proto.CodeAgyNotLoggedIn, nil) || strings.Contains(rec.Body.String(), "private-value") {
			t.Fatalf("unexpected legacy refusal: %d %s", rec.Code, rec.Body)
		}
		if delivered != "" && out["delivered"] != delivered {
			t.Fatalf("lost delivery evidence %q: %v", delivered, out)
		}
	}
}
