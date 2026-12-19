package httpauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestCenterLoginBoundaries(t *testing.T) {
	handler := func(name string) http.HandlerFunc {
		return func(writer http.ResponseWriter, request *http.Request) {
			_, _ = writer.Write([]byte(name + " " + request.Method + " " + request.RequestURI))
		}
	}
	center := CenterLogins(handler("browser"), handler("password"), handler("protected"))
	for _, test := range []struct{ method, path, destination string }{
		{"GET", "/api/v1/auth/password/state?name=x", "password"},
		{"POST", "/api/v1/auth/browser-login/approve", "browser"},
		{"OPTIONS", "/api/v1/auth/browser-login/", "browser"},
		{"GET", "/api/v1/auth/password", "protected"},
		{"POST", "/api/v1/auth/password-reset/start", "protected"},
		{"POST", "/api/v1/auth/browser-login-extra/start", "protected"},
		{"GET", "/api/v1/auth/extension-loopback/example", "protected"},
	} {
		recorder := httptest.NewRecorder()
		center.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
		if got := recorder.Body.String(); got != test.destination+" "+test.method+" "+test.path {
			t.Errorf("unexpected dispatch: %s", got)
		}
	}
}

func TestRejectedLoopbackNeverDispatches(t *testing.T) {
	valid := strings.Repeat("AbCdEf0123_-", 4)
	for _, test := range []struct {
		origin, token, query string
		direct               bool
		status               int
	}{
		{"http://localhost:7777", valid, "code=x", false, 403},
		{"https://localhost:7777", valid, "code=x", true, 403},
		{"http://other.example.com", valid, "code=x", true, 403},
		{"http://localhost:7777", "bad", "code=x", true, 410},
		{"http://localhost:7777", valid, "state=" + strings.Repeat("s", 4097), true, 400},
	} {
		request := httptest.NewRequest(http.MethodGet, test.origin+extwire.LoopbackCallbackPrefix+test.token+"?"+test.query, nil)
		request.SetPathValue("token", test.token)
		recorder := httptest.NewRecorder()
		LoopbackCallback(recorder, request, "en", test.direct, func(context.Context, extwire.LoopbackAuthCallbackParams) extwire.LoopbackAuthOutcome {
			t.Fatal("rejected callback reached a manager")
			return extwire.LoopbackOutcomeFailed
		})
		if recorder.Code != test.status || recorder.Header().Get("Referrer-Policy") != "no-referrer" || recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("Content-Security-Policy") != "default-src 'none'" {
			t.Errorf("%s: status %d, headers %v", test.origin, recorder.Code, recorder.Header())
		}
	}
}
