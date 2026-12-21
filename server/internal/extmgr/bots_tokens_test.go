package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lark"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// Sentinels of what the fake extension hands out or is handed: none may show in a log line, an answer, an error or
// the saved settings.
const (
	sentinelBotTenant  = "synthetic-tenant-token-e2f1"
	sentinelBotUser    = "synthetic-user-token-0b7c"
	sentinelBotRefresh = "synthetic-refresh-token-a913"
	sentinelBotCode    = "synthetic-auth-code-33d0"
	testTokenProvider  = "example-tokens/feishu"
)

// fakeLarkTokens stands in for an installed lark_token_providers extension (botHub.tokenCalls).
type fakeLarkTokens struct {
	mu                     sync.Mutex
	tenant, user, endpoint int
	providers              []string
	err                    error
	userParams             []wire.LarkUserTokenParams
}

func (f *fakeLarkTokens) larkTenantToken(_ context.Context, provider, appID, domain string) (wire.LarkTenantTokenResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tenant++
	f.providers = append(f.providers, provider)
	if f.err != nil {
		return wire.LarkTenantTokenResult{}, f.err
	}
	return wire.LarkTenantTokenResult{AccessToken: sentinelBotTenant, ExpiresIn: 7200}, nil
}

func (f *fakeLarkTokens) larkUserToken(_ context.Context, provider string, p wire.LarkUserTokenParams) (wire.LarkUserTokenResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user++
	f.userParams = append(f.userParams, p)
	if f.err != nil {
		return wire.LarkUserTokenResult{}, f.err
	}
	return wire.LarkUserTokenResult{AccessToken: sentinelBotUser, ExpiresIn: 7200, RefreshToken: sentinelBotRefresh}, nil
}

func (f *fakeLarkTokens) larkEndpoint(context.Context, string, string, string) (wire.LarkEndpointResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpoint++
	if f.err != nil {
		return wire.LarkEndpointResult{}, f.err
	}
	return wire.LarkEndpointResult{}, errors.New("no long connection in tests")
}

func (f *fakeLarkTokens) counts() (tenant, user, endpoint int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tenant, f.user, f.endpoint
}

func (f *fakeLarkTokens) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// logLines keeps every log line of a manager.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// newTokenBotWorld is newBotWorld (the bot on with its app secret) with the provider calls faked and every log line
// kept.
func newTokenBotWorld(t *testing.T) (*botWorld, *fakeLarkTokens, *logLines) {
	t.Helper()
	needsLarkModule(t)
	h := newTestManager(t)
	logs := &logLines{}
	prev := h.opts.Logf
	h.opts.Logf = func(format string, args ...any) {
		logs.mu.Lock()
		logs.lines = append(logs.lines, fmt.Sprintf(format, args...))
		logs.mu.Unlock()
		prev(format, args...)
	}
	fake := &fakeLarkTokens{}
	h.bots.tokenCalls = fake
	st := newBotStore()
	h.store = st
	a := withAssistant(h)
	api := newFakeOpenAPI(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startBots(ctx)
	mux := http.NewServeMux()
	h.botRoutes(mux)
	w := &botWorld{h: h, st: st, api: api, a: a, mux: mux, ctx: ctx}
	if code, out := w.do(t, "PUT", "/api/v1/bots/feishu",
		fmt.Sprintf(`{"enabled":true,"app_id":"cli_test","app_secret":"s3cret","domain":%q,"features":{"main":true}}`, api.srv.URL)); code != 200 {
		t.Fatalf("enable: %d %v", code, out)
	}
	w.botStarted(t)
	return w, fake, logs
}

// noSentinel fails the test when any of the fake extension's values shows in s.
func noSentinel(t *testing.T, where, s string) {
	t.Helper()
	for _, v := range []string{sentinelBotTenant, sentinelBotUser, sentinelBotRefresh, sentinelBotCode, "s3cret"} {
		if strings.Contains(s, v) {
			t.Fatalf("%s carries %q:\n%s", where, v, s)
		}
	}
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Switching tries one tenant token through the extension and the bot's info with it; then the choice is saved, the
// kept secret deleted, and the bot runs on the extension's tokens: the secret exchange is never called again.
func TestBotSwitchesToTokensFromAnExtension(t *testing.T) {
	w, fake, logs := newTokenBotWorld(t)
	secretExchanges := w.api.count("/open-apis/auth/v3/tenant_access_token/internal")
	botInfos := w.api.count("/open-apis/bot/v3/info")

	code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`)
	if code != http.StatusOK {
		t.Fatalf("switch: %d %v", code, out)
	}
	// has_secret keeps meaning "the credentials are ready" for older clients; secret_stored says no secret is kept.
	if out["token_source"] != "extension" || out["token_provider"] != testTokenProvider || out["has_secret"] != true ||
		out["configured"] != true || out["secret_stored"] != false {
		t.Fatalf("view after the switch: %v", out)
	}
	// The status is the provider's last answer: the switch's test, or already the reconnected bot's first call (its
	// long connection fails in this world).
	status, _ := out["token_status"].(map[string]any)
	if status == nil || status["at"] == nil || (status["ok"] != true && status["call"] != botTokenCallEndpoint) {
		t.Fatalf("status after the switch: %v", out["token_status"])
	}
	set := w.settings()
	if set.SecretEnc != "" || set.TokenSource != botTokenSourceExtension || set.TokenProvider != testTokenProvider || set.AppID != "cli_test" {
		t.Fatalf("saved: %+v", set)
	}
	if strings.Contains(storedBotSettings(w), "secret_enc") {
		t.Fatalf("the stored settings still hold a secret: %s", storedBotSettings(w))
	}
	if w.api.count("/open-apis/bot/v3/info") <= botInfos {
		t.Fatal("the switch did not call bot info")
	}
	w.botStarted(t)
	eventually(t, 5*time.Second, "the restarted bot's token and endpoint from the extension", func() bool {
		tenant, _, endpoint := fake.counts()
		return tenant >= 2 && endpoint >= 1
	})
	if n := w.api.count("/open-apis/auth/v3/tenant_access_token/internal"); n != secretExchanges {
		t.Fatalf("the app secret was exchanged %d more times", n-secretExchanges)
	}
	fake.mu.Lock()
	for _, p := range fake.providers {
		if p != testTokenProvider {
			t.Fatalf("asked provider %q", p)
		}
	}
	fake.mu.Unlock()
	_, view := w.do(t, "GET", "/api/v1/bots/feishu", "")
	noSentinel(t, "the bot view", asJSON(view))
	noSentinel(t, "the saved settings", storedBotSettings(w))
	noSentinel(t, "the log", logs.all())
	w.st.mu.Lock()
	audit := asJSON(w.st.audit)
	w.st.mu.Unlock()
	if !strings.Contains(audit, testTokenProvider) {
		t.Fatalf("the switch was not recorded: %s", audit)
	}
	noSentinel(t, "the audit", audit)
}

// storedBotSettings is the bot's settings as stored.
func storedBotSettings(w *botWorld) string {
	w.st.mu.Lock()
	defer w.st.mu.Unlock()
	return string(w.st.vals[botSettingsKey])
}

// A failed try changes nothing: the secret stays, the bot keeps it, and the answer says why without any value.
func TestBotTokenSwitchFailureChangesNothing(t *testing.T) {
	w, fake, logs := newTokenBotWorld(t)
	fake.fail(errors.New("the provider refused this app"))
	before := w.settings()
	code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`)
	if code != http.StatusBadGateway || !strings.Contains(fmt.Sprint(out["error"]), "the provider refused this app") {
		t.Fatalf("switch: %d %v", code, out)
	}
	after := w.settings()
	if after.SecretEnc == "" || after.SecretEnc != before.SecretEnc || after.TokenSource != "" || after.TokenProvider != "" {
		t.Fatalf("a failed try changed the settings: %+v", after)
	}
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{}`); code != http.StatusBadRequest {
		t.Fatalf("no provider: %d %v", code, out)
	}
	noSentinel(t, "the answer", asJSON(out))
	noSentinel(t, "the log", logs.all())
}

// With tokens from an extension, its failure fails the bot's calls: nothing falls back to a secret, neither the one
// deleted nor one left in hub.json, and the status says what failed.
func TestBotTokensNeverFallBackToASecret(t *testing.T) {
	w, fake, logs := newTokenBotWorld(t)
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	w.botStarted(t)
	w.h.cfg.Bots.Feishu = FeishuBotConfig{AppID: "cli_test", AppSecret: "s3cret", Domain: w.api.srv.URL}
	secretExchanges := w.api.count("/open-apis/auth/v3/tenant_access_token/internal")
	fake.fail(errors.New("provider unavailable"))
	w.h.restartBot()
	w.h.bots.mu.Lock()
	api := w.h.bots.api
	w.h.bots.mu.Unlock()
	if api == nil {
		t.Fatal("no client")
	}
	if _, err := api.BotInfo(t.Context()); err == nil || !strings.Contains(err.Error(), "provider unavailable") {
		t.Fatalf("bot info with a failing extension: %v", err)
	}
	if n := w.api.count("/open-apis/auth/v3/tenant_access_token/internal"); n != secretExchanges {
		t.Fatalf("fell back to the secret %d times", n-secretExchanges)
	}
	_, view := w.do(t, "GET", "/api/v1/bots/feishu", "")
	status, _ := view["token_status"].(map[string]any)
	if status == nil || status["ok"] != false || !strings.Contains(fmt.Sprint(status["error"]), "provider unavailable") {
		t.Fatalf("status: %v", view["token_status"])
	}
	// The settings chose the extension and manager.json still holds a secret: the page says it is ignored.
	if view["config_secret_ignored"] != true {
		t.Fatalf("no hint about manager.json's secret: %v", view)
	}
	noSentinel(t, "the log", logs.all())
}

// The user sync's primary app gets the extension's tokens, and a user token from a code or a refresh token goes
// through it with the grant's own fields.
func TestBotTokensServeTheUserSync(t *testing.T) {
	w, fake, _ := newTokenBotWorld(t)
	if w.h.botAppTokens(t.Context()) != nil {
		t.Fatal("a token source with the app secret")
	}
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	host := larkSyncHost{h: w.h}
	if id, secret, _ := host.PrimaryApp(t.Context()); id != "cli_test" || secret != "" {
		t.Fatalf("primary app: %q %q", id, secret)
	}
	src := host.PrimaryTokens(t.Context())
	if src == nil {
		t.Fatal("no token source for the primary app")
	}
	ans, err := src.UserToken(t.Context(), larksyncwire.UserTokenGrant{GrantType: larksyncwire.GrantAuthorizationCode,
		Code: sentinelBotCode, RedirectURI: "https://hub.example/lark-oauth", CodeVerifier: "verifier"})
	if err != nil || ans.AccessToken != sentinelBotUser || ans.RefreshToken != sentinelBotRefresh {
		t.Fatalf("user token: %+v %v", ans, err)
	}
	fake.mu.Lock()
	p := fake.userParams[0]
	fake.mu.Unlock()
	if string(p.AppID) != "cli_test" || string(p.GrantType) != "authorization_code" || p.Code != sentinelBotCode || p.RedirectUri != "https://hub.example/lark-oauth" ||
		p.Domain != w.api.srv.URL {
		t.Fatalf("user token params: %+v", p)
	}
}

// Saving the same app keeps the extension; another app needs the source chosen again; an app secret switches back.
func TestBotTokensSettingsRules(t *testing.T) {
	w, _, _ := newTokenBotWorld(t)
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	same := fmt.Sprintf(`{"app_id":"cli_test","domain":%q}`, w.api.srv.URL+"/") // the same cloud, written another way
	if code, out := w.do(t, "PUT", "/api/v1/bots/feishu", same); code != 200 || w.settings().TokenSource != botTokenSourceExtension {
		t.Fatalf("same app: %d %v %+v", code, out, w.settings())
	}
	other := fmt.Sprintf(`{"app_id":"cli_other","domain":%q}`, w.api.srv.URL)
	if code, out := w.do(t, "PUT", "/api/v1/bots/feishu", other); code == 200 || w.settings().AppID != "cli_test" {
		t.Fatalf("another app without a secret: %d %v", code, out)
	}
	if p, ok := w.h.beginFeishuRegistration(t.Context(), ""); ok || p.Error == "" {
		t.Fatalf("registration with tokens from an extension: %+v %v", p, ok)
	}
	w.h.cfg.Lark.CLI = &lark.CLIConfig{Bin: "lark-cli-not-installed"}
	if profile, err := w.h.resolveLarkCLIProfile(t.Context()); err != nil || profile == managedLarkCLIProfile {
		t.Fatalf("lark-cli profile with tokens from an extension: %q %v", profile, err)
	}
	w.h.cfg.Lark.CLI = nil
	back := fmt.Sprintf(`{"app_id":"cli_test","app_secret":"n3w-secret","domain":%q}`, w.api.srv.URL)
	if code, out := w.do(t, "PUT", "/api/v1/bots/feishu", back); code != 200 {
		t.Fatalf("back to the secret: %d %v", code, out)
	}
	if set := w.settings(); set.TokenSource != "" || set.TokenProvider != "" || set.SecretEnc == "" {
		t.Fatalf("after entering a secret: %+v", set)
	}
	_, view := w.do(t, "GET", "/api/v1/bots/feishu", "")
	if view["token_source"] != "secret" || view["has_secret"] != true {
		t.Fatalf("view: %v", view)
	}
}

// hub.json may choose the extension too: its secret, if still there, is ignored and the page says so.
func TestBotTokensFromHubJSONIgnoreItsSecret(t *testing.T) {
	needsLarkModule(t)
	h := newTestManager(t)
	h.store = newBotStore()
	h.cfg.Bots.Feishu = FeishuBotConfig{AppID: "cli_cfg", AppSecret: "cfg-s3cret", TokenSource: "extension", TokenProvider: testTokenProvider}
	h.bots.mu.Lock()
	if err := h.loadBotsLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	id, secret, _, fromConfig, err := h.botCredentialsLocked()
	provider, ok := h.botTokenProviderLocked()
	h.bots.mu.Unlock()
	if id != "cli_cfg" || secret != "" || !fromConfig || err != nil || provider != testTokenProvider || !ok {
		t.Fatalf("credentials: %q %q %v %v; provider %q %v", id, secret, fromConfig, err, provider, ok)
	}
	v := h.botView(t.Context())
	if v.TokenSource != "extension" || !v.ConfigSecretIgnored || !v.HasSecret || !v.Configured || v.SecretStored {
		t.Fatalf("view: %+v", v.botTokenFields)
	}
	if strings.Contains(asJSON(v), "cfg-s3cret") {
		t.Fatal("the view carries hub.json's secret")
	}
}

// hub.json's token_source is read in any case; another value is said and gets the app no tokens, never its secret.
func TestBotTokenSourceConfigIsChecked(t *testing.T) {
	for _, tc := range []struct{ in, want, provider string }{
		{"", "", testTokenProvider}, {"secret", "secret", testTokenProvider}, {" Extension ", "extension", testTokenProvider},
		{"extensions", "extension", ""},
	} {
		var warnings []string
		c := FeishuBotConfig{AppID: "cli_cfg", AppSecret: "cfg-s3cret", TokenSource: tc.in, TokenProvider: testTokenProvider}
		c.checkTokenSource(&warnings)
		if c.TokenSource != tc.want || c.TokenProvider != tc.provider || (len(warnings) > 0) != (tc.provider == "") {
			t.Fatalf("%q: %+v, warnings %q", tc.in, c, warnings)
		}
		if strings.Contains(strings.Join(warnings, " "), "cfg-s3cret") {
			t.Fatal("the warning carries the secret")
		}
	}
}

// With tokens from an extension the bot is set up: a paired, connected bot's channel is connected, and binding the
// channel goes on to done (or pairing), never back to the credentials step.
func TestBotTokensKeepTheChannelConfigured(t *testing.T) {
	w, _, _ := newTokenBotWorld(t)
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	p, err := w.h.bindFeishuStep(t.Context(), "", nil, false)
	if err != nil || p.Step == "credentials" || p.Done {
		t.Fatalf("unpaired bind step: %+v %v", p, err)
	}
	w.h.bots.mu.Lock()
	w.h.bots.set.Owner = &BotOwner{OpenID: "ou_owner", ChatID: "oc_owner", Name: "owner"}
	w.h.bots.mu.Unlock()
	v := w.h.botView(t.Context())
	if !v.Configured || !v.HasSecret || v.SecretStored {
		t.Fatalf("view: configured %v has_secret %v secret_stored %v", v.Configured, v.HasSecret, v.SecretStored)
	}
	v.Error, v.Connected = "", true // a live connection: this world has none
	if ch := w.h.feishuChannelFromBotView(t.Context(), v); ch.State != channel.StateConnected || ch.Error != "" {
		t.Fatalf("channel: %s %q", ch.State, ch.Error)
	}
	p, err = w.h.bindFeishuStep(t.Context(), "", nil, false)
	if err != nil || !p.Done {
		t.Fatalf("paired bind step: %+v %v", p, err)
	}
	askedCredentials := false
	credentials := func(string) connector.Prompt { askedCredentials = true; return connector.Prompt{Step: "credentials"} }
	if p, err := w.h.pollFeishuRegistration(t.Context(), credentials); err != nil || askedCredentials || p.Step == "credentials" {
		t.Fatalf("registration poll: %+v %v", p, err)
	}
}

// Testing the extension in use changes nothing: no save, no reconnect, no credentials record, the pairing kept; only
// the status says how it went. With the App Secret there is nothing to test.
func TestBotTokenSourceTestChangesNothing(t *testing.T) {
	w, fake, logs := newTokenBotWorld(t)
	if code, _ := w.do(t, "POST", "/api/v1/bots/feishu/token-source/test", `{}`); code != http.StatusConflict {
		t.Fatalf("a test in secret mode: %d", code)
	}
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	w.botStarted(t)
	w.h.bots.mu.Lock()
	w.h.bots.set.Owner = &BotOwner{OpenID: "ou_owner", ChatID: "oc_owner"}
	api := w.h.bots.api
	w.h.bots.mu.Unlock()
	before, audits := storedBotSettings(w), auditRows(w)
	tenant, _, _ := fake.counts()

	code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source/test", `{"app_id":"cli_edited"}`)
	status, _ := out["token_status"].(map[string]any)
	if code != 200 || status == nil || status["call"] != botTokenCallTest || status["ok"] != true {
		t.Fatalf("test: %d %v", code, out)
	}
	if n, _, _ := fake.counts(); n != tenant+1 {
		t.Fatalf("the test asked for %d tenant tokens, want a fresh one", n-tenant)
	}
	w.h.bots.mu.Lock()
	same, owner, app := w.h.bots.api == api, w.h.bots.set.Owner, w.h.bots.set.AppID
	w.h.bots.mu.Unlock()
	if !same || owner == nil || app != "cli_test" {
		t.Fatalf("the test changed the bot: reconnected %v owner %v app %s", !same, owner, app)
	}
	if storedBotSettings(w) != before || auditRows(w) != audits {
		t.Fatal("the test saved the settings or recorded a credentials change")
	}
	// The switch itself refuses another app while the extension supplies the tokens: the pairing is never dropped by it.
	for _, body := range []string{`{"provider":"` + testTokenProvider + `","app_id":"cli_edited"}`,
		`{"provider":"` + testTokenProvider + `","domain":"lark"}`} {
		if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", body); code != http.StatusConflict {
			t.Fatalf("switch to another app in extension mode: %d %v", code, out)
		}
	}
	if storedBotSettings(w) != before || w.settings().Owner == nil {
		t.Fatal("a refused switch changed the settings or the pairing")
	}
	fake.fail(errors.New("the provider refused this app"))
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source/test", `{}`); code != http.StatusBadGateway ||
		!strings.Contains(fmt.Sprint(out["error"]), "the provider refused this app") {
		t.Fatalf("failing test: %d %v", code, out)
	}
	if storedBotSettings(w) != before {
		t.Fatal("a failed test changed the settings")
	}
	noSentinel(t, "the log", logs.all())
}

func auditRows(w *botWorld) string {
	w.st.mu.Lock()
	defer w.st.mu.Unlock()
	return asJSON(w.st.audit)
}

// Switching removes lark-cli's managed profile when it holds this app's secret, and no other profile.
func TestBotTokensRemoveTheManagedLarkCLIProfile(t *testing.T) {
	for _, tc := range []struct {
		name, profileApp string
		removed          bool
	}{{"the bot's app", "cli_test", true}, {"another app", "cli_unrelated", false}} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, _ := newTokenBotWorld(t)
			args := filepath.Join(t.TempDir(), "args")
			bin, _ := fakeLarkCLI(t, "printf '%s\\n' \"$*\" >> '"+args+"'\n"+
				"case \"$*\" in *'profile list'*) printf '[{\"name\":\"persona\",\"appId\":\""+tc.profileApp+"\"},{\"name\":\"mine\",\"appId\":\"cli_mine\"}]\\n' ;;\n"+
				"*) printf '{}\\n' ;; esac")
			w.h.cfg.Lark.CLI = &lark.CLIConfig{Bin: bin}
			t.Cleanup(func() { w.h.cfg.Lark.CLI = nil })
			if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
				t.Fatalf("switch: %d %v", code, out)
			}
			raw, _ := os.ReadFile(args)
			if got := strings.Contains(string(raw), "profile remove persona"); got != tc.removed {
				t.Fatalf("removed %v, want %v; lark-cli ran:\n%s", got, tc.removed, raw)
			}
			if strings.Contains(string(raw), "profile remove mine") {
				t.Fatal("another profile was removed")
			}
		})
	}
}

// End to end through an installed provider program (no faked calls): the switch asks it over the protocol with the
// app, the contribution and the app's domain, and the bot then runs on it.
func TestBotTokenSourceThroughAnInstalledProvider(t *testing.T) {
	needsLarkModule(t)
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	out := filepath.Join(t.TempDir(), "calls.jsonl")
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+larkTokenProviderPackage(t, out, "feishu")+`"}`)
	if c, body := call(t, mux, "POST", "/api/v1/plugins/-/install", master, fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); c != 200 {
		t.Fatalf("install: %d %v", c, body)
	}
	const provider = "example-tokens/tokens"
	waitLong(t, "the provider running", func() bool {
		_, hp, err := h.extensions.larkTokenProvider(provider, "feishu")
		return err == nil && hp != nil
	})
	withAssistant(h)
	api := newFakeOpenAPI(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startBots(ctx)
	bots := http.NewServeMux()
	h.botRoutes(bots)
	w := &botWorld{h: h, api: api, mux: bots, ctx: ctx}
	// Not switched on: no long connection is opened in this test, only the switch's own calls are made.
	if code, out := w.do(t, "PUT", "/api/v1/bots/feishu", fmt.Sprintf(`{"app_id":"cli_e2e","app_secret":"s3cret","domain":%q}`, api.srv.URL)); code != 200 {
		t.Fatalf("credentials: %d %v", code, out)
	}
	code, view := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+provider+`"}`)
	if code != 200 || view["token_source"] != "extension" || view["token_provider"] != provider || view["token_provider_name"] != "Example Tokens" {
		t.Fatalf("switch: %d %v", code, view)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c struct {
			Method string                     `json:"method"`
			Params wire.LarkTenantTokenParams `json:"params"`
		}
		if json.Unmarshal([]byte(line), &c) == nil && c.Method == "tenant" {
			got = append(got, fmt.Sprintf("%s %s %s", c.Params.Contribution, c.Params.AppID, c.Params.Domain))
		}
	}
	if want := "tokens cli_e2e " + api.srv.URL; len(got) != 1 || got[0] != want {
		t.Fatalf("tenant calls %q, want one %q", got, want)
	}
	if n := api.count("/open-apis/bot/v3/info"); n < 2 {
		t.Fatalf("bot info called %d times, want the secret's check and the switch's", n)
	}
	if n := api.count("tenant_access_token"); n != 1 {
		t.Fatalf("the secret was exchanged %d times, want only for the secret's own check", n)
	}
	// The provider's extension now says, for its turn-off and uninstall confirmations, that the bot depends on it; it
	// still does once it is off, for the uninstall.
	for _, step := range []string{"on", "off"} {
		if step == "off" {
			if c, body := call(t, mux, "PUT", "/api/v1/extensions/example-tokens/-/enabled", master, `{"enabled":false}`); c != 200 {
				t.Fatalf("turn off: %d %v", c, body)
			}
		}
		c, detail := call(t, mux, "GET", "/api/v1/extensions/example-tokens/-/", master, "")
		warnings, _ := detail["turn_off_warnings"].([]any)
		if c != 200 || len(warnings) != 1 || fmt.Sprint(warnings[0]) == "" {
			t.Fatalf("detail with the extension %s: %d %v", step, c, detail["turn_off_warnings"])
		}
		if step == "on" && !strings.Contains(fmt.Sprint(warnings[0]), "Example Tokens") {
			t.Fatalf("the warning does not name the provider: %v", warnings[0])
		}
	}
}

// Switching cannot remove lark-cli's managed profile when it is lark-cli's only one (lark-cli refuses), and the
// profile still holds the App Secret: the bot view says so, read from lark-cli's own list, until the owner removes it.
// With the App Secret in use the managed profile is the bot's own and nothing is said.
func TestBotTokensSayTheManagedLarkCLIProfileIsKept(t *testing.T) {
	w, _, logs := newTokenBotWorld(t)
	dir := t.TempDir()
	list := filepath.Join(dir, "profiles.json")
	setList := func(json string) {
		t.Helper()
		if err := os.WriteFile(list, []byte(json+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// lark-cli 1.0.101's answers: profile list marks the default active; remove refuses the only profile.
	bin, _ := fakeLarkCLI(t, "case \"$*\" in\n"+
		"*'profile list'*) cat '"+list+"' ;;\n"+
		"*'profile remove'*) printf '{\"ok\":false,\"error\":{\"type\":\"validation\",\"message\":\"cannot remove the only profile\"}}\\n'; exit 2 ;;\n"+
		"*) printf '{}\\n' ;; esac")
	w.h.cfg.Lark.CLI = &lark.CLIConfig{Bin: bin}
	t.Cleanup(func() { w.h.cfg.Lark.CLI = nil })
	larkcli := func() map[string]any {
		t.Helper()
		_, view := w.do(t, "GET", "/api/v1/bots/feishu", "")
		v, _ := view["larkcli"].(map[string]any)
		if v == nil {
			t.Fatalf("no larkcli view: %v", view)
		}
		return v
	}

	setList(`[{"name":"persona","appId":"cli_test","active":true}]`)
	if v := larkcli(); v["managed_profile_kept"] != nil || v["managed_profile_active"] != nil {
		t.Fatalf("the App Secret's own managed profile is reported: %v", v)
	}
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	if !strings.Contains(logs.all(), "remove the managed profile") {
		t.Fatalf("the refused removal is not logged:\n%s", logs.all())
	}
	if v := larkcli(); v["managed_profile_kept"] != true || v["managed_profile_active"] != true {
		t.Fatalf("a kept, active managed profile: %v", v)
	}
	// The owner added another profile and made it lark-cli's default: the secret is still in the managed one.
	setList(`[{"name":"persona","appId":"cli_test","active":false},{"name":"mine","appId":"cli_mine","active":true}]`)
	if v := larkcli(); v["managed_profile_kept"] != true || v["managed_profile_active"] != nil {
		t.Fatalf("a kept managed profile that is not the default: %v", v)
	}
	// Removed: nothing more to say.
	setList(`[{"name":"mine","appId":"cli_mine","active":true}]`)
	if v := larkcli(); v["managed_profile_kept"] != nil || v["managed_profile_active"] != nil {
		t.Fatalf("after the owner removed it: %v", v)
	}
}

// In extension mode the app is locked, and clearing it (app_id "", what the settings' "Use another app" sends) is the
// way to another one: the app, its token source and the pairing go, the audit says so, and another app can then get
// its tokens from the extension.
func TestBotTokensClearTheAppToUseAnother(t *testing.T) {
	w, _, _ := newTokenBotWorld(t)
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	w.h.bots.mu.Lock()
	w.h.bots.set.Owner = &BotOwner{OpenID: "ou_owner", ChatID: "oc_owner", Name: "owner"}
	w.h.bots.mu.Unlock()
	next := fmt.Sprintf(`{"provider":"%s","app_id":"cli_next","domain":%q}`, testTokenProvider, w.api.srv.URL)
	if code, _ := w.do(t, "POST", "/api/v1/bots/feishu/token-source", next); code != http.StatusConflict {
		t.Fatalf("another app while locked: %d", code)
	}

	code, view := w.do(t, "PUT", "/api/v1/bots/feishu", `{"app_id":""}`)
	if code != 200 || view["app_id"] != "" || view["token_source"] != "secret" || view["configured"] != false || view["owner"] != nil {
		t.Fatalf("clear: %d %v", code, view)
	}
	if set := w.settings(); set.AppID != "" || set.TokenSource != "" || set.TokenProvider != "" || set.SecretEnc != "" || set.Owner != nil {
		t.Fatalf("settings after clearing: %+v", set)
	}
	audits := auditRows(w)
	if !strings.Contains(audits, `"cleared":true`) || !strings.Contains(audits, `"owner_reset":true`) {
		t.Fatalf("the clearing is not recorded: %s", audits)
	}
	if code, view := w.do(t, "POST", "/api/v1/bots/feishu/token-source", next); code != 200 || view["app_id"] != "cli_next" || view["token_source"] != "extension" {
		t.Fatalf("another app after clearing: %d %v", code, view)
	}
}

// manager.json's token_source written wrong: the view says the file is at fault (not "an extension () is not
// installed"), and every token call fails with words that say where to fix it, never with a secret.
func TestBotTokenSourceInvalidConfigIsShown(t *testing.T) {
	needsLarkModule(t)
	for _, tc := range []struct {
		name, source, provider string
		invalid                bool
	}{
		{"misspelled", "extensions", testTokenProvider, true},
		{"no provider named", "extension", "", false},
		{"valid", "extension", testTokenProvider, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestManager(t)
			h.store = newBotStore()
			c := FeishuBotConfig{AppID: "cli_cfg", AppSecret: "cfg-s3cret", TokenSource: tc.source, TokenProvider: tc.provider}
			var warnings []string
			c.checkTokenSource(&warnings)
			h.cfg.Bots.Feishu = c
			v := h.botView(t.Context())
			if v.ConfigTokenSourceInvalid != tc.invalid || v.TokenSource != botTokenSourceExtension || !v.FromConfig {
				t.Fatalf("view: invalid %v source %q from_config %v", v.ConfigTokenSourceInvalid, v.TokenSource, v.FromConfig)
			}
			if tc.provider != "" && !tc.invalid {
				return
			}
			src := h.botAppTokens(t.Context())
			if src == nil {
				t.Fatal("the app fell back to its secret")
			}
			_, _, err := src.(*botTokens).TenantToken(t.Context())
			var te *larkTokenError
			if !errors.As(err, &te) || te.Code != "no_provider" || !te.FinalToken() {
				t.Fatalf("token call: %v", err)
			}
			for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				text := te.Text(l)
				if !strings.Contains(text, "manager.json") || strings.Contains(text, "()") || strings.Contains(text, "（）") {
					t.Fatalf("%s: %q", l, text)
				}
			}
			if strings.Contains(asJSON(h.botView(t.Context())), "cfg-s3cret") {
				t.Fatal("the view carries manager.json's secret")
			}
		})
	}
}

// The extension whose contribution supplies the bot app's tokens says so in its detail, for the clients' turn-off
// and uninstall confirmations; a pack says it for a member it would switch off. No other extension, and nothing in
// secret mode.
func TestBotTokensWarnBeforeTheirExtensionGoes(t *testing.T) {
	w, _, _ := newTokenBotWorld(t)
	extID, _, _ := strings.Cut(testTokenProvider, "/")
	if got := w.h.botTokenTurnOffWarnings(t.Context(), []string{extID}, i18n.En); got != nil {
		t.Fatalf("secret mode: %q", got)
	}
	if code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`"}`); code != 200 {
		t.Fatalf("switch: %d %v", code, out)
	}
	for _, tc := range []struct {
		ids  []string
		want bool
	}{{[]string{extID}, true}, {[]string{"a-pack", extID}, true}, {[]string{"another-extension"}, false}, {nil, false}} {
		got := w.h.botTokenTurnOffWarnings(t.Context(), tc.ids, i18n.En)
		if (len(got) == 1) != tc.want || len(got) > 1 {
			t.Fatalf("%v: %q", tc.ids, got)
		}
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		got := w.h.botTokenTurnOffWarnings(t.Context(), []string{extID}, l)
		if len(got) != 1 || strings.Contains(got[0], "{provider}") {
			t.Fatalf("%s: %q", l, got)
		}
	}
}

// Switching to tokens for another app ends the pairing, and the meeting joins the owner picked go with them (#32149),
// as when they unpair.
func TestBotTokenSwitchToAnotherAppForgetsTheOwnersJoins(t *testing.T) {
	w, _, _ := newTokenBotWorld(t)
	svc := installFakeMeetingService(w.h)
	w.pair(t)
	svc.mu.Lock()
	before := svc.forgotOwner
	svc.mu.Unlock()
	code, out := w.do(t, "POST", "/api/v1/bots/feishu/token-source", `{"provider":"`+testTokenProvider+`","app_id":"cli_other"}`)
	if code != http.StatusOK {
		t.Fatalf("switch: %d %v", code, out)
	}
	if out["owner"] != nil {
		t.Fatalf("still paired after moving to another app: %v", out["owner"])
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.forgotOwner != before+1 {
		t.Fatalf("ForgetOwner calls = %d, want %d: the owner's joins outlived their pairing", svc.forgotOwner, before+1)
	}
}
