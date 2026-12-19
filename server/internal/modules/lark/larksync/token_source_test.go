package larksync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
	"github.com/nwverse/persona/server/internal/modules/lark/larkauth"
)

// primaryTokens is an extension supplying the primary app's tokens.
type primaryTokens struct {
	tenants atomic.Int32
}

func (p *primaryTokens) TenantToken(context.Context) (string, time.Duration, error) {
	p.tenants.Add(1)
	return "synthetic-tenant", time.Hour, nil
}

func (p *primaryTokens) Endpoint(context.Context) (string, time.Duration, error) {
	return "", 0, errors.New("not here")
}

func (p *primaryTokens) UserToken(context.Context, larksyncwire.UserTokenGrant) (larksyncwire.UserTokenAnswer, error) {
	return larksyncwire.UserTokenAnswer{}, errors.New("not here")
}

// With tokens from an extension, the primary app is that source and no secret, even one the host still reports.
func TestPrimaryAppUsesItsTokenSource(t *testing.T) {
	w := newServiceWorld(t)
	src := &primaryTokens{}
	w.host.primaryApp = larksyncwire.App{AppID: "cli_primary", AppSecret: "left-over-secret", Domain: "feishu", Tokens: src}
	st, err := w.svc.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	app, err := w.svc.app(t.Context(), &st, larksyncwire.PrimaryBot)
	if err != nil {
		t.Fatal(err)
	}
	if app.AppSecret != "" || app.Tokens != src || app.AppID != "cli_primary" {
		t.Fatalf("app = %+v", app)
	}
	code, out := w.do(t, "GET", "/api/v1/bots/feishu/sync", "")
	if code != http.StatusOK || !strings.Contains(mustJSON(t, out), `"has_secret":true`) {
		t.Fatalf("view: %d %v", code, out)
	}
}

// The redirect URL is configured with the extension's tenant token; when that cannot be done the device flow, which
// needs the secret, is skipped for adding the redirect URL by hand. No request carries a secret.
func TestAuthorizeWithTokenSourceSkipsTheDeviceFlow(t *testing.T) {
	var deviceHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "secret") {
			t.Errorf("%s carries a secret", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/application/v7/applications/cli_primary/config":
			if r.Header.Get("Authorization") != "Bearer synthetic-tenant" {
				t.Errorf("config authorization = %q", r.Header.Get("Authorization"))
			}
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991672,
				"msg": "Access denied. One of the following scopes is required: [application:application:patch]"})
		case "/oauth/v1/device_authorization":
			deviceHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "dc", "user_code": "UC", "expires_in": 600})
		default:
			t.Errorf("unexpected platform request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := newServiceWorld(t)
	src := &primaryTokens{}
	w.host.primaryApp = larksyncwire.App{AppID: "cli_primary", Domain: "feishu", Tokens: src}
	w.svc.userAuth = larkauth.NewUserAuth(srv.URL, srv.URL, srv.Client())

	code, out := w.do(t, "POST", "/api/v1/bots/feishu/sync/bots/primary/authorize", `{"redirect_uri":"`+testRedirect+`"}`)
	if code != http.StatusOK || out["mode"] != modeManual {
		t.Fatalf("got %d %v, want the manual redirect setup", code, out)
	}
	if deviceHits.Load() != 0 {
		t.Fatalf("the device flow was tried %d times", deviceHits.Load())
	}
	if src.tenants.Load() == 0 {
		t.Fatal("the extension was not asked for the tenant token")
	}
}

// What needs the app secret answers plainly instead: a meeting's one-tap device authorization and adding scopes by
// registration.
func TestTokenSourceRefusesWhatNeedsTheSecret(t *testing.T) {
	w := newServiceWorld(t)
	w.host.primaryApp = larksyncwire.App{AppID: "cli_primary", Domain: "feishu", Tokens: &primaryTokens{}}
	if link, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); !errors.Is(err, errTokensFromExtension) || link != "" {
		t.Fatalf("AskOwner = %q, %v; want errTokensFromExtension", link, err)
	}
	code, out := w.do(t, "POST", "/api/v1/bots/feishu/sync/bots/primary/scopes", `{"tier":"docs_standard"}`)
	if code != http.StatusConflict || !strings.Contains(mustJSON(t, out), "tokens_from_extension") {
		t.Fatalf("scopes: %d %v", code, out)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
