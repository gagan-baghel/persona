package larkauth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/larkauth/internal/wire"
)

func TestAuthorizationAndExpiry(t *testing.T) {
	const redirect = "https://hub.example.com/callback"
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /open-apis/authen/v2/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		var grant map[string]string
		if err := json.NewDecoder(r.Body).Decode(&grant); err != nil {
			t.Error(err)
			return
		}
		switch calls.Add(1) {
		case 1:
			if grant["grant_type"] != "authorization_code" || grant["code_verifier"] != verifier || grant["redirect_uri"] != redirect {
				t.Error("code exchange does not match the authorization request")
			}
			_, _ = w.Write([]byte(`{"access_token":"short","refresh_token":"grant","refresh_token_expires_in":600}`))
		case 2:
			if grant["grant_type"] != "refresh_token" || grant["refresh_token"] != "grant" {
				t.Error("refresh did not use the original grant")
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":20064,"error":"invalid_grant","msg":"synthetic-private-message"}`))
		default:
			t.Error("single-use grant retried")
		}
	})
	mux.HandleFunc("GET /open-apis/authen/v1/user_info", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer short" {
			t.Error("identity request missing the issued token")
		}
		_, _ = w.Write([]byte(`{"data":{"open_id":"ou_owner","tenant_key":"tenant"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	app := App{AppID: "cli_test", AppSecret: "synthetic", Open: srv.URL, Accounts: srv.URL}
	page, err := url.Parse(AuthorizeURL(app.Accounts, string(app.AppID), redirect, "a+b", verifier, []string{"read", " ", "read", "offline_access"}))
	if err != nil {
		t.Fatal(err)
	}
	q := page.Query()
	if q.Get("code_challenge") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" || q.Get("state") != "a+b" ||
		q.Get("scope") != "read offline_access" || strings.Contains(page.String(), verifier) {
		t.Fatal("incorrect authorization challenge, state or scopes")
	}
	client := NewClient(srv.Client(), func() time.Time { return now }, app, nil)
	tok, err := client.Exchange(t.Context(), "code", redirect, verifier)
	if err != nil || tok.OpenID != "ou_owner" || tok.TenantKey != "tenant" || !tok.ExpiresAt.Equal(now) ||
		!tok.RefreshExpiresAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("wrong owner or expiry for missing expires_in: %v", err)
	}
	_, err = client.Refresh(t.Context(), tok.RefreshToken)
	var failure *Error
	if !errors.As(err, &failure) || failure.Kind != wire.ErrKindInvalidGrant || failure.Code != 20064 ||
		strings.Contains(err.Error(), "synthetic-private-message") || calls.Load() != 2 {
		t.Fatal("revocation was lost, retried or leaked provider text")
	}
}

func TestCLIIdentityUsesTheCurrentClock(t *testing.T) {
	const raw = `{"app_id":"cli_test","missingScopes":["write"],"user":{"open_id":"ou_owner",
		"user_name":"Test","status":"needs-refresh","token_status":"needs_refresh","scope":"read read",
		"missing_scopes":["write","share"],"expires_at":"2025-12-31T23:00:00Z","refresh_expires_at":"2026-01-01T00:00:00Z"}}`
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	before, err := DecodeCLI([]byte(raw), at.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !before.LoggedIn || before.Expired || before.AppID != "cli_test" || before.OpenID != "ou_owner" ||
		!slices.Equal(before.GrantedScopes, []string{"read"}) || !slices.Equal(before.MissingScopes, []string{"write", "share"}) {
		t.Fatalf("legacy refreshable login: %+v", before)
	}
	if got, err := DecodeCLI([]byte(raw), at); err != nil || got.LoggedIn || !got.Expired {
		t.Fatal("cached report stayed signed in at refresh expiry")
	}
}

func TestCLIBrand(t *testing.T) {
	for domain, want := range map[string]string{"": "feishu", "feishu": "feishu", " LARK ": "lark", "larksuite": "lark",
		"https://open.larksuite.com/": "lark", "https://open.example.com": "feishu"} {
		if got := CLIBrand(domain); got != want {
			t.Errorf("brand for %q = %q, want %q", domain, got, want)
		}
	}
}
