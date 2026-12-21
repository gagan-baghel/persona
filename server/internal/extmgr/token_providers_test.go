package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The synthetic values the fake provider gives and is given: no log line, error, audit row or event may carry one.
const (
	larkTenantSentinel     = "synthetic-tenant-token-4b1e"
	larkUserSentinel       = "synthetic-user-token-9c2d"
	larkCodeSentinel       = "synthetic-auth-code-5e6f"
	larkVerifierSentinel   = "synthetic-code-verifier-0a1b"
	larkOldRefreshSentinel = "synthetic-refresh-token-old-77aa"
	larkNewRefreshSentinel = "synthetic-refresh-token-new-31f0"
)

var larkSentinels = []string{larkTenantSentinel, larkUserSentinel, larkCodeSentinel, larkVerifierSentinel, larkOldRefreshSentinel,
	larkNewRefreshSentinel}

// serveLarkTokenProviderExtensionForTest answers lark_tokens calls by the app id (cli_ok, cli_refused, cli_invalid,
// cli_limited, cli_unavailable, cli_slow, cli_empty, cli_big, cli_spaces, cli_zero, cli_http, cli_boom) and writes each
// call's method and params as a line of JSON to LARK_TOKENS_OUT.
func serveLarkTokenProviderExtensionForTest() {
	out := os.Getenv("LARK_TOKENS_OUT")
	var mu sync.Mutex
	note := func(method string, params json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()
		if f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			b, _ := json.Marshal(map[string]any{"method": method, "params": params})
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: "example-tokens", Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{
			"lark_tokens": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
				note(method, params)
				var p wire.LarkUserTokenParams
				_ = json.Unmarshal(params, &p)
				switch p.AppID {
				case "cli_refused": // a provider that echoes what it was sent: the hub takes it out of its words
					return nil, &rpc.Error{Code: "refused", Message: "the platform\nsaid no to " + p.Code + " " + p.RefreshToken + " " + p.CodeVerifier}
				case "cli_invalid":
					return nil, &rpc.Error{Code: "invalid_grant", Message: "grant " + p.RefreshToken + " gone"}
				case "cli_limited":
					return nil, &rpc.Error{Code: "rate_limited", Message: "slow down", Data: json.RawMessage(`{"retry_after": 30}`)}
				case "cli_unavailable":
					return nil, &rpc.Error{Code: "unavailable", Message: "its own credential is not ready"}
				case "cli_slow": // never answers: the hub's timeout ends the call; the program's end releases this one
					<-ctx.Done()
					return nil, ctx.Err()
				case "cli_boom":
					return nil, errors.New("the provider fell over")
				}
				switch method {
				case "tenant":
					r := wire.LarkTenantTokenResult{AccessToken: larkTenantSentinel, ExpiresIn: 7200}
					switch p.AppID {
					case "cli_empty":
						r.AccessToken = ""
					case "cli_big":
						r.AccessToken = strings.Repeat("x", larkTokenMost+1)
					case "cli_spaces":
						r.AccessToken = "two words"
					case "cli_zero":
						r.ExpiresIn = 0
					}
					return r, nil
				case "user":
					r := wire.LarkUserTokenResult{AccessToken: larkUserSentinel, ExpiresIn: 7200, RefreshToken: larkNewRefreshSentinel,
						RefreshTokenExpiresIn: 604800, Scope: "offline_access im:message", TokenType: "Bearer"}
					if p.AppID == "cli_big" {
						r.RefreshToken = strings.Repeat("x", larkTokenMost+1)
					}
					return r, nil
				case "endpoint":
					r := wire.LarkEndpointResult{URL: "wss://ws.example.com/ws/v2?service_id=7", ClientConfig: &wire.LarkEndpointClientConfig{PingInterval: 90, ReconnectCount: -1}}
					if p.AppID == "cli_http" {
						r.URL = "https://ws.example.com/ws/v2"
					}
					return r, nil
				}
				return nil, pserve.UnknownMethod(method)
			}}})
}

func larkTokenProviderPackage(t *testing.T, out string, kinds ...string) string {
	dir := t.TempDir()
	self, _ := os.Executable()
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bin", "tokens"), []byte("#!/bin/sh\nPERSONA_TEST_PLUGIN=larktokens exec "+self+" \"$@\"\n"), 0o755)
	k, _ := json.Marshal(kinds)
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": "example-tokens", "name": "Example Tokens", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/tokens"}, "env": {"LARK_TOKENS_OUT": %q}},
		"contributes": {"lark_token_providers": [{"id": "tokens", "name": "Example Tokens", "kinds": %s}]}}`,
		runtime.GOOS+"-"+runtime.GOARCH, out, k)
	_ = os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644)
	return dir
}

func TestLarkTokenProviders(t *testing.T) {
	h, store := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	ctx := context.Background()
	const provider = "example-tokens/tokens"
	code := func(err error) string {
		var le *larkTokenError
		if !errors.As(err, &le) {
			return fmt.Sprintf("not a larkTokenError: %v", err)
		}
		return le.Code
	}
	clean := func(what string, s string) {
		t.Helper()
		for _, v := range larkSentinels {
			if strings.Contains(s, v) {
				t.Fatalf("%s carries %s: %s", what, v, s)
			}
		}
	}
	checkErr := func(what string, err error, want string) {
		t.Helper()
		if code(err) != want {
			t.Fatalf("%s: want %s, got %v", what, want, err)
		}
		var le *larkTokenError
		errors.As(err, &le)
		for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			text := le.Text(l)
			if strings.Contains(text, "\n") {
				t.Fatalf("%s: the provider's words on one line: %q", what, text)
			}
			clean(what+" ("+string(l)+")", text)
		}
		clean(what, err.Error())
	}

	if _, err := h.larkTenantToken(ctx, provider, "cli_ok", "feishu"); code(err) != "no_provider" {
		t.Fatalf("no provider installed: %v", err)
	}
	if got := h.larkTokenProviders("feishu"); len(got) != 0 {
		t.Fatal(got)
	}

	out := filepath.Join(t.TempDir(), "calls.jsonl")
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+larkTokenProviderPackage(t, out, "feishu")+`"}`)
	if !strings.Contains(fmt.Sprint(pv["permissions"]), "lark_token_provider") {
		t.Fatalf("the install page says it supplies the app tokens: %v", pv["permissions"])
	}
	if c, body := call(t, mux, "POST", "/api/v1/plugins/-/install", master, fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); c != 200 {
		t.Fatalf("install: %d %v", c, body)
	}
	waitLong(t, "the provider running", func() bool {
		ps := h.larkTokenProviders("feishu")
		if len(ps) != 1 || ps[0].ID() != provider || ps[0].Name() != "Example Tokens" {
			return false
		}
		_, hp, err := h.extensions.larkTokenProvider(provider, "feishu")
		return err == nil && hp != nil
	})
	if got := h.larkTokenProviders("lark"); len(got) != 0 {
		t.Fatalf("it declares feishu only: %+v", got)
	}

	// The tenant token: asked each time (the caller keeps it until it expires), with the app and the resolved domain.
	for range 2 {
		r, err := h.larkTenantToken(ctx, provider, "cli_ok", "")
		if err != nil || r.AccessToken != larkTenantSentinel || r.ExpiresIn != 7200 {
			t.Fatalf("tenant: %+v %v", r, err)
		}
	}
	// The user's token from an authorization code, then from a refresh token.
	u, err := h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_ok", Domain: "feishu", GrantType: wire.LarkUserGrantTypeAuthorizationCode,
		Code: larkCodeSentinel, RedirectUri: "https://hub.example.com/lark/callback", CodeVerifier: larkVerifierSentinel})
	if err != nil || u.AccessToken != larkUserSentinel || u.RefreshToken != larkNewRefreshSentinel || u.RefreshTokenExpiresIn != 604800 ||
		u.Scope != "offline_access im:message" || u.TokenType != "Bearer" || u.ExpiresIn != 7200 {
		t.Fatalf("user code: %+v %v", u, err)
	}
	u, err = h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_ok", Domain: "https://open.feishu.cn/",
		GrantType: wire.LarkUserGrantTypeRefreshToken, RefreshToken: larkOldRefreshSentinel})
	if err != nil || u.AccessToken != larkUserSentinel || u.RefreshToken != larkNewRefreshSentinel {
		t.Fatalf("user refresh: %+v %v", u, err)
	}
	// The long connection's address.
	e, err := h.larkEndpoint(ctx, provider, "cli_ok", "feishu")
	if err != nil || e.URL != "wss://ws.example.com/ws/v2?service_id=7" || e.ClientConfig == nil || e.ClientConfig.PingInterval != 90 ||
		e.ClientConfig.ReconnectCount != -1 {
		t.Fatalf("endpoint: %+v %v", e, err)
	}

	// What the provider was asked: one call per request, the contribution filled in, the domain resolved.
	raw, _ := os.ReadFile(out)
	var calls []struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if c.Method != "initialize" && c.Method != "shutdown" {
			calls = append(calls, c)
		}
	}
	var methods []string
	for _, c := range calls {
		methods = append(methods, c.Method)
	}
	if !slices.Equal(methods, []string{"tenant", "tenant", "user", "user", "endpoint"}) {
		t.Fatalf("calls: %v", methods)
	}
	var tp wire.LarkTenantTokenParams
	_ = json.Unmarshal(calls[0].Params, &tp)
	if tp != (wire.LarkTenantTokenParams{Contribution: "tokens", AppID: "cli_ok", Domain: "https://open.feishu.cn"}) {
		t.Fatalf("tenant params: %+v", tp)
	}
	var up wire.LarkUserTokenParams
	_ = json.Unmarshal(calls[2].Params, &up)
	if up != (wire.LarkUserTokenParams{Contribution: "tokens", AppID: "cli_ok", Domain: "https://open.feishu.cn", GrantType: "authorization_code",
		Code: larkCodeSentinel, RedirectUri: "https://hub.example.com/lark/callback", CodeVerifier: larkVerifierSentinel}) {
		t.Fatalf("user code params: %+v", up)
	}
	up = wire.LarkUserTokenParams{}
	_ = json.Unmarshal(calls[3].Params, &up)
	if up != (wire.LarkUserTokenParams{Contribution: "tokens", AppID: "cli_ok", Domain: "https://open.feishu.cn", GrantType: "refresh_token",
		RefreshToken: larkOldRefreshSentinel}) {
		t.Fatalf("user refresh params: %+v", up)
	}
	if strings.Contains(string(calls[0].Params), "secret") || strings.Contains(string(calls[4].Params), "secret") {
		t.Fatalf("nothing about a secret goes to the provider: %s %s", calls[0].Params, calls[4].Params)
	}

	// Failures: the provider's code when the protocol names it, its words cleaned, never a token, code or refresh token.
	for app, want := range map[string]string{
		"cli_refused": "refused", "cli_invalid": "invalid_grant", "cli_limited": "rate_limited", "cli_unavailable": "unavailable",
		"cli_empty": "bad_answer", "cli_big": "too_long", "cli_spaces": "bad_answer", "cli_zero": "bad_answer", "cli_boom": "failed",
	} {
		_, err := h.larkTenantToken(ctx, provider, app, "feishu")
		checkErr("tenant "+app, err, want)
		var le *larkTokenError
		if errors.As(err, &le) && want == "rate_limited" && le.RetryAfter != 30 {
			t.Fatalf("the provider's wait is kept: %v", le.RetryAfter)
		}
	}
	for _, grant := range []wire.LarkUserTokenParams{
		{AppID: "cli_refused", Domain: "feishu", GrantType: "authorization_code", Code: larkCodeSentinel, CodeVerifier: larkVerifierSentinel, RedirectUri: "https://hub.example.com/cb"},
		{AppID: "cli_refused", Domain: "feishu", GrantType: "refresh_token", RefreshToken: larkOldRefreshSentinel},
	} {
		_, err := h.larkUserToken(ctx, provider, grant)
		checkErr("user refused "+string(grant.GrantType), err, "refused")
		var le *larkTokenError
		if errors.As(err, &le) && !strings.Contains(le.Text(i18n.En), "the platform said no to …") {
			t.Fatalf("the provider's words with what was sent taken out: %q", le.Text(i18n.En))
		}
	}
	_, err = h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_invalid", Domain: "feishu", GrantType: "refresh_token", RefreshToken: larkOldRefreshSentinel})
	checkErr("user invalid grant", err, "invalid_grant")
	_, err = h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_big", Domain: "feishu", GrantType: "refresh_token", RefreshToken: larkOldRefreshSentinel})
	checkErr("user big refresh token", err, "too_long")
	_, err = h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_ok", Domain: "feishu", GrantType: "authorization_code"})
	checkErr("no code", err, "failed")
	_, err = h.larkUserToken(ctx, provider, wire.LarkUserTokenParams{AppID: "cli_ok", Domain: "feishu", GrantType: "password", Code: larkCodeSentinel})
	checkErr("an unknown grant", err, "failed")
	_, err = h.larkEndpoint(ctx, provider, "cli_http", "feishu")
	checkErr("endpoint not wss", err, "bad_answer")
	_, err = h.larkTenantToken(ctx, provider, "cli_ok", "lark")
	checkErr("a cloud it does not declare", err, "wrong_kind")
	_, err = h.larkTenantToken(ctx, "example-tokens/other", "cli_ok", "feishu")
	checkErr("an unknown contribution", err, "no_provider")

	// No answer in time: failed, and the caller may try again later.
	was := larkTokenCallTimeout
	larkTokenCallTimeout = 300 * time.Millisecond
	_, err = h.larkTenantToken(ctx, provider, "cli_slow", "feishu")
	larkTokenCallTimeout = was
	checkErr("slow", err, "failed")
	if !strings.Contains(err.Error(), "no answer in") {
		t.Fatalf("a timeout says so: %v", err)
	}

	// What the hub recorded: the app, the call and the result, never a value.
	issued, failed := 0, 0
	for _, a := range store.audits() {
		if a.plugin != "example-tokens" {
			continue
		}
		clean("audit row", string(a.detail))
		switch a.action {
		case "lark_token_issued":
			issued++
		case "lark_token_failed":
			failed++
		default:
			continue
		}
		var d map[string]any
		_ = json.Unmarshal(a.detail, &d)
		keys := slices.Sorted(func(yield func(string) bool) {
			for k := range d {
				if !yield(k) {
					return
				}
			}
		})
		if a.actor != "settings" || !slices.Equal(keys, []string{"app_id", "call", "result"}) {
			t.Fatalf("the actor is the setting, the detail the app, call and result: %q %s", a.actor, a.detail)
		}
	}
	if issued != 5 || failed != 18 { // the one before the install is recorded on the id the setting names
		t.Fatalf("each call recorded on the provider: %d issued, %d failed", issued, failed)
	}
	lines, _ := h.extensions.stats.of("example-tokens").Lines(-1, "", 0)
	sawOK := false
	for _, l := range lines {
		clean("log line", l.Text)
		sawOK = sawOK || strings.Contains(l.Text, "lark_tokens.tenant for app cli_ok: ok")
	}
	if !sawOK {
		t.Fatalf("the calls are logged by app and result: %+v", lines)
	}

	// Too many in a minute: refused before reaching it.
	h.extensions.larkTokens.mu.Lock()
	h.extensions.larkTokens.seen, h.extensions.larkTokens.most = nil, 1
	h.extensions.larkTokens.mu.Unlock()
	if _, err := h.larkTenantToken(ctx, provider, "cli_ok", "feishu"); err != nil {
		t.Fatal(err)
	}
	_, err = h.larkTenantToken(ctx, provider, "cli_ok", "feishu")
	checkErr("limited", err, "rate_limited")
	h.extensions.larkTokens.mu.Lock()
	h.extensions.larkTokens.seen, h.extensions.larkTokens.most = nil, larkTokenCallsMost
	h.extensions.larkTokens.mu.Unlock()

	// Switched off: no provider any more, and nothing falls back.
	if c, _ := call(t, mux, "PUT", "/api/v1/extensions/example-tokens/-/enabled", master, `{"enabled": false}`); c != 200 {
		t.Fatalf("switch off: %d", c)
	}
	waitLong(t, "the provider gone", func() bool { return len(h.larkTokenProviders("")) == 0 })
	_, err = h.larkTenantToken(ctx, provider, "cli_ok", "feishu")
	checkErr("switched off", err, "no_provider")
}
