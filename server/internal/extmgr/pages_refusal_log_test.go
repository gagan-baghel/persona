package extmgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// A refused pages request says why twice: to the app in its language (not the generic "the extension request
// failed"), and in the log, which otherwise has only the status. A device that can only answer is logged with its role.
func TestPagesUIRefusalSaysWhy(t *testing.T) {
	h, _ := extensionTestHub(t)
	var mu sync.Mutex
	var logs []string
	h.opts.Logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	logged := func(want string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, line := range logs {
			if strings.Contains(line, want) {
				return true
			}
		}
		return false
	}
	mux := h.routes()
	const reason = "assistant-page-watch.refresh_nothing"
	h.opts.Pages = &fakePages{refuse: &PagesError{Status: http.StatusForbidden, Code: "no_grant", Err: i18n.ErrEnglish(reason)}}
	post := func(token string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/api/v1/extensions/-pages/-/ui/pg_0123456789abcdef", strings.NewReader(`{"action":"persona.refresh"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept-Language", "zh-Hans")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, out := post(deviceToken("phone", roleFull))
	if code != http.StatusForbidden || out["code"] != "no_grant" || out["error"] != i18n.T(i18n.ZhHans, reason) {
		t.Fatalf("the app is not told why: %d %v", code, out)
	}
	if want := fmt.Sprintf(`pages ui pg_0123456789abcdef: refused "persona.refresh": 403 no_grant: %s`, i18n.T(i18n.En, reason)); !logged(want) {
		t.Fatalf("the log does not say why (want %q): %q", want, logs)
	}

	if code, _ := post(deviceToken("watch", roleAnswer)); code != http.StatusForbidden {
		t.Fatalf("an answer-only device: %d", code)
	}
	if want := `extension ui -pages/pg_0123456789abcdef: refused: the device's role is "answer", not full access`; !logged(want) {
		t.Fatalf("the log does not say why the device was refused (want %q): %q", want, logs)
	}
}
