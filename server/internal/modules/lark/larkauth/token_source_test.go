package larkauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// Sentinels of what an extension hands back or is handed: none may reach a request of the hub's or an error's words.
const (
	sentinelSourceAccess  = "synthetic-user-access-4c1e"
	sentinelSourceRefresh = "synthetic-user-refresh-9d2b"
	sentinelSourceCode    = "synthetic-auth-code-71aa"
)

// fakeTokenSource is an extension supplying an app's tokens: it records each grant and answers from answer/err.
type fakeTokenSource struct {
	mu     sync.Mutex
	grants []larksyncwire.UserTokenGrant
	answer larksyncwire.UserTokenAnswer
	err    error
}

func (s *fakeTokenSource) TenantToken(context.Context) (string, time.Duration, error) {
	return "synthetic-tenant", time.Hour, nil
}

func (s *fakeTokenSource) Endpoint(context.Context) (string, time.Duration, error) {
	return "", 0, errors.New("not in these tests")
}

func (s *fakeTokenSource) UserToken(_ context.Context, g larksyncwire.UserTokenGrant) (larksyncwire.UserTokenAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grants = append(s.grants, g)
	return s.answer, s.err
}

// sourceApp is testApp with its tokens from src and no secret.
func sourceApp(src larksyncwire.TokenSource) larksyncwire.App {
	return larksyncwire.App{AppID: testApp.AppID, Domain: testApp.Domain, Tokens: src}
}

// noSecretPlatform is a fake platform that fails the test on any request carrying a secret, Basic authentication or
// a token-endpoint call.
func noSecretPlatform(t *testing.T) *fakePlatform {
	f := newFakePlatform(t)
	f.handle(tokenPath, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the token endpoint was called with tokens from an extension")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
	})
	f.handle(devicePath, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the device endpoint was called with tokens from an extension")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
	})
	return f
}

func checkNoSecret(t *testing.T, r *http.Request) {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	for _, bad := range []string{"app_secret", "client_secret", "AppSecret", testApp.AppSecret} {
		if strings.Contains(string(body), bad) || strings.Contains(r.URL.RawQuery, bad) {
			t.Errorf("%s %s carries %q", r.Method, r.URL.Path, bad)
		}
	}
	if _, _, ok := r.BasicAuth(); ok {
		t.Errorf("%s %s uses Basic authentication", r.Method, r.URL.Path)
	}
}

// An authorization code goes to the extension with its redirect URI and verifier, once; the platform sees only the
// user token it returned (whose token it is), never a secret.
func TestExchangeAsksTheTokenSource(t *testing.T) {
	f := noSecretPlatform(t)
	f.handle(userInfoPath, func(w http.ResponseWriter, r *http.Request) {
		checkNoSecret(t, r)
		if got := r.Header.Get("Authorization"); got != "Bearer "+sentinelSourceAccess {
			t.Errorf("user info authorization = %q", got)
		}
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]any{
			"open_id": "ou_owner", "union_id": "on_owner", "tenant_key": "tenant_1", "name": "Test Owner"}})
	})
	src := &fakeTokenSource{answer: larksyncwire.UserTokenAnswer{AccessToken: sentinelSourceAccess, ExpiresIn: 7200,
		RefreshToken: sentinelSourceRefresh, RefreshExpiresIn: 7 * 86400, Scope: "offline_access docx:document:readonly",
		TokenType: "Bearer"}}

	tok, err := f.auth().Exchange(t.Context(), sourceApp(src), sentinelSourceCode, testRedirect, "verifier-1")
	if err != nil {
		t.Fatal(err)
	}
	want := larksyncwire.UserTokenGrant{GrantType: larksyncwire.GrantAuthorizationCode, Code: sentinelSourceCode,
		RedirectURI: testRedirect, CodeVerifier: "verifier-1"}
	if len(src.grants) != 1 || src.grants[0] != want {
		t.Fatalf("grants = %+v, want one %+v", src.grants, want)
	}
	if tok.AccessToken != sentinelSourceAccess || tok.RefreshToken != sentinelSourceRefresh || !tok.ExpiresAt.Equal(testNow.Add(2*time.Hour)) ||
		!tok.RefreshExpiresAt.Equal(testNow.Add(7*24*time.Hour)) || tok.OpenID != "ou_owner" || len(tok.Scopes) != 2 {
		t.Fatalf("token = %+v", tok)
	}
}

// A refresh asks the extension each time (nothing is kept of a refresh token there), keeps the old refresh token when
// none comes back, and rotates it when one does.
func TestRefreshAsksTheTokenSourceEachTime(t *testing.T) {
	f := noSecretPlatform(t)
	f.handle(userInfoPath, func(w http.ResponseWriter, r *http.Request) {
		checkNoSecret(t, r)
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"open_id": "ou_owner"}})
	})
	src := &fakeTokenSource{answer: larksyncwire.UserTokenAnswer{AccessToken: sentinelSourceAccess, ExpiresIn: 7200}}
	u := f.auth()
	tok, err := u.Refresh(t.Context(), sourceApp(src), sentinelSourceRefresh)
	if err != nil {
		t.Fatal(err)
	}
	if tok.RefreshToken != sentinelSourceRefresh {
		t.Fatalf("refresh token = %q, want the old one kept", tok.RefreshToken)
	}
	src.answer.RefreshToken = "rotated-refresh"
	tok, err = u.Refresh(t.Context(), sourceApp(src), sentinelSourceRefresh)
	if err != nil {
		t.Fatal(err)
	}
	if tok.RefreshToken != "rotated-refresh" {
		t.Fatalf("refresh token = %q, want the rotated one", tok.RefreshToken)
	}
	if len(src.grants) != 2 {
		t.Fatalf("source asked %d times, want 2", len(src.grants))
	}
	for _, g := range src.grants {
		if g != (larksyncwire.UserTokenGrant{GrantType: larksyncwire.GrantRefreshToken, RefreshToken: sentinelSourceRefresh}) {
			t.Fatalf("grant = %+v", g)
		}
	}
}

// The extension's failure is the call's: its kind passes through, nothing else is tried (the token endpoint fails
// the test), and an answer without a token is a failure too.
func TestTokenSourceFailureIsFinal(t *testing.T) {
	f := noSecretPlatform(t)
	for _, tc := range []struct {
		name string
		src  *fakeTokenSource
		kind string
	}{
		{"invalid grant", &fakeTokenSource{err: &larksyncwire.Error{Kind: larksyncwire.ErrKindInvalidGrant, Op: "token", Msg: "authorize again"}}, larksyncwire.ErrKindInvalidGrant},
		{"rate limited", &fakeTokenSource{err: &larksyncwire.Error{Kind: larksyncwire.ErrKindRateLimited, Op: "token", RetryAfter: time.Minute}}, larksyncwire.ErrKindRateLimited},
		{"plain error", &fakeTokenSource{err: errors.New("provider down")}, larksyncwire.ErrKindOther},
		{"no token", &fakeTokenSource{answer: larksyncwire.UserTokenAnswer{ExpiresIn: 60}}, larksyncwire.ErrKindOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.auth().Refresh(t.Context(), sourceApp(tc.src), sentinelSourceRefresh)
			var e *larksyncwire.Error
			if !errors.As(err, &e) || e.Kind != tc.kind {
				t.Fatalf("err = %v, want kind %s", err, tc.kind)
			}
			if strings.Contains(err.Error(), sentinelSourceRefresh) {
				t.Fatalf("the error carries the refresh token: %v", err)
			}
			_, err = f.auth().Exchange(t.Context(), sourceApp(tc.src), sentinelSourceCode, testRedirect, "")
			if err == nil || strings.Contains(err.Error(), sentinelSourceCode) {
				t.Fatalf("exchange err = %v", err)
			}
		})
	}
	if n := f.count(http.MethodPost + " " + tokenPath); n != 0 {
		t.Fatalf("token endpoint called %d times", n)
	}
}

// The device flow authenticates with the app secret: with tokens from an extension it is refused before any request.
func TestDeviceFlowRefusedWithTokenSource(t *testing.T) {
	f := noSecretPlatform(t)
	app := sourceApp(&fakeTokenSource{})
	if _, err := f.auth().DeviceBegin(t.Context(), app, []string{"offline_access"}); err == nil {
		t.Fatal("DeviceBegin succeeded with tokens from an extension")
	}
	if _, err := f.auth().DevicePoll(t.Context(), app, "device-code"); err == nil {
		t.Fatal("DevicePoll succeeded with tokens from an extension")
	}
	if n := f.count(http.MethodPost+" "+devicePath) + f.count(http.MethodPost+" "+tokenPath); n != 0 {
		t.Fatalf("%d requests sent", n)
	}
}
