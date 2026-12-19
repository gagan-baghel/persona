package models

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models/fallback"
	"github.com/nwverse/persona/server/internal/assistant/models/probeutil"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// "Test connection" / "Fetch models" for a provider being added or edited (#2455, docs/integrations/launchers.md): the manager itself talks to the
// gateway. POST /api/v1/launchers/test sends a short request using the configured protocol;
// POST /api/v1/launchers/discover reads model pages and fills in metadata from the built-in catalog.
// Neither ever puts the key or a header value in what it answers. A probe sends the credential header a launch would
// send (probeTarget's auth); "auto" finds it and says which one the gateway took (#5329).

// ProbeTimeout bounds one request to the gateway (a var for the tests).
var ProbeTimeout = 30 * time.Second

// ProbeInput is the provider to talk to: a stored one by name, what the request gives overriding it. Auth is one of
// the probeAuth* methods; "" leaves the choice to probeTarget.
type ProbeInput struct {
	Kind      string                 `json:"kind,omitempty"`
	Fallbacks []proto.FallbackTarget `json:"fallbacks,omitempty"`
	Name      string                 `json:"name"`
	API       string                 `json:"api"`
	BaseURL   string                 `json:"base_url"`
	Auth      string                 `json:"auth"`
	APIKey    string                 `json:"api_key"`
	Headers   *string                `json:"headers"`
	Model     string                 `json:"model"`
	// Nil follows the saved default; an explicit empty string tests clearing it.
	Effort *string `json:"effort"`
	// Preset fills in the address and the model left empty (GET /api/v1/launchers/presets), so a key alone is tested.
	Preset string `json:"preset"`
	// ViaMachine: the computer the requests go through (models_via.go); nil keeps the stored one, "" this manager.
	ViaMachine *string `json:"via_machine"`
	// Agent: the agent the provider runs as the form has it (claude, codex, …; "" for a direct API connection), so
	// discovery asks a gateway's capability report about the protocol it goes on (capabilityProtocol); nil (an app
	// that doesn't send it) keeps a stored provider's own.
	Agent *string `json:"agent"`
}

// The credential header(s) a probe sends (probeTarget.auth). A request naming none ("") gets the stored provider's
// method, else the preset's, else both headers (a client from before auth was read).
const (
	probeAuthBoth   = ""        // none named: both x-api-key and Authorization: Bearer
	ProbeAuthAPIKey = "api_key" // x-api-key only
	ProbeAuthBearer = "bearer"  // Authorization: Bearer only
	ProbeAuthAuto   = "auto"    // Bearer, then x-api-key when the gateway refuses the key (send)
)

// launchAuth is the header a provider stored with auth launches with: the predicate personad launch uses
// (proto.ManagedLauncher.BearerAuth), so a probe sends what a launch sets.
func launchAuth(auth string) string {
	if (proto.ManagedLauncher{Auth: auth}).BearerAuth() {
		return ProbeAuthBearer
	}
	return ProbeAuthAPIKey
}

// probeTarget is a resolved gateway: everything needed for one request.
type probeTarget struct {
	base, storedBase, Key, Headers, model, effort, proxy, noProxy, Api, Kind, Via, sessionID string `json:"-"`
	models                                                                                   []proto.ProviderModel
	// storedRefresh is true when discovery targets a stored provider as saved, without draft credential/endpoint overrides.
	storedRefresh bool
	// Agent is the agent the request names, else a stored provider's (AgentType); "" for neither.
	Agent string `json:"-"`
	// chatAlias resolves a stored Chat provider's legacy tier aliases for a connection test, not model discovery.
	chatAlias *StoredLauncher
	// through sends the requests through via's node (models_via.go).
	through http.RoundTripper
	// auth is the credential header(s) the requests send (probeAuth*); send settles auto on the first request.
	auth string
}

func sameProbeGateway(stored proto.ManagedLauncher, override, reqAPI string, reqAgent *string) bool {
	return probeutil.SameProbeGateway(stored, override, reqAPI, reqAgent)
}

func (c *Component) ProbeTarget(ctx context.Context, in ProbeInput) (probeTarget, error) {
	var t probeTarget
	switch in.Auth {
	case probeAuthBoth, ProbeAuthAPIKey, ProbeAuthBearer, ProbeAuthAuto:
	default:
		return t, i18n.Err("assistant-models_launchers.err_auth")
	}
	auth := in.Auth
	var stored *proto.ManagedLauncher
	if in.Name != "" {
		list := c.StoredLaunchers(ctx)
		i := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == in.Name })
		if i < 0 {
			return t, i18n.Err("assistant-models_probe.err_no_provider", i18n.Args{"name": in.Name})
		}
		l := list[i]
		stored = &l.ManagedLauncher
		via := l.ViaMachine
		if in.ViaMachine != nil {
			via = *in.ViaMachine // the form's destination wins, including an explicit empty manager-only probe
		}
		key, sealed, via, err := c.openRoutedManagedKey(ctx, l, via)
		if err != nil {
			if _, ref := c.KeyReference(sealed); ref {
				return t, err // the provider extension's words
			}
			return t, i18n.Err("assistant-models_probe.err_open_key")
		}
		headers, err := c.OpenKey(l.HeadersSealed)
		if err != nil {
			return t, i18n.Err("assistant-models_probe.err_open_headers")
		}
		storedRefresh := l.ChannelAlias == "" &&
			strings.TrimSpace(in.APIKey) == "" &&
			in.Headers == nil &&
			strings.TrimSpace(in.Preset) == "" &&
			in.ViaMachine == nil &&
			(strings.TrimSpace(in.BaseURL) == "" || sameProbeGateway(l.ManagedLauncher, in.BaseURL, in.API, in.Agent)) &&
			(strings.TrimSpace(in.API) == "" || in.API == l.API) &&
			(in.Agent == nil || strings.TrimSpace(*in.Agent) == l.Agent)
		t = probeTarget{base: l.BaseURL, storedBase: l.BaseURL, Key: key, Headers: headers, model: l.Model, effort: l.Effort, proxy: l.Proxy, noProxy: l.NoProxy, Api: l.API, Kind: l.Kind, Via: via,
			models: l.Models, storedRefresh: storedRefresh, Agent: l.AgentType()}
		if l.Kind == "api" && l.API == "chat" {
			t.chatAlias = &l
		}
		if t.Kind == "" {
			t.Kind = "launcher" // Stored entries without kind are legacy launchers.
		}
		// None named: the stored one. Codex and Antigravity launch with their own key variables (OPENAI_API_KEY,
		// GEMINI_API_KEY; node managedEnv), which auth does not choose, so they keep both headers whatever a client
		// names (the iOS and Android editors send the stored auth for every provider).
		if a := l.AgentType(); a == "codex" || a == "agy" {
			auth = probeAuthBoth
		} else if auth == "" {
			auth = launchAuth(l.Auth)
		}
	}
	if b := strings.TrimSpace(in.BaseURL); b != "" {
		// The stored key and headers only go to the stored gateway: another address gets just what the request brings.
		if stored != nil && !sameProbeGateway(*stored, b, in.API, in.Agent) {
			t.Key, t.Headers = "", ""
		}
		t.base = b
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		t.Key = k
	}
	if in.Headers != nil {
		t.Headers = *in.Headers
	}
	if in.ViaMachine != nil {
		t.Via = strings.TrimSpace(*in.ViaMachine)
	}
	if m := strings.TrimSpace(in.Model); m != "" {
		t.model = m
	}
	if in.Effort != nil {
		t.effort = strings.TrimSpace(*in.Effort)
	}
	if in.Agent != nil {
		t.Agent = strings.TrimSpace(*in.Agent)
	}
	if in.Preset != "" {
		pr, ok := c.PresetByID(ctx, in.Preset)
		if !ok {
			return t, errNoPreset
		}
		if in.Name == "" {
			t.Kind = pr.Kind
			if t.Kind == "" {
				t.Kind = "launcher"
			}
		}
		if strings.TrimSpace(t.base) == "" {
			t.base = pr.BaseURL
		}
		if t.model == "" {
			t.model = PresetModel(pr)
		}
		if t.Api == "" {
			t.Api = pr.API
		}
		if auth == "" { // none named, nothing stored: the preset's
			auth = launchAuth(pr.Auth) // saving from the preset without auth stores the preset's (presetFill)
		}
	}
	if in.API != "" {
		t.Api = in.API
	}
	if t.Api != "" && t.Api != "messages" && t.Api != "responses" && t.Api != "chat" {
		return t, i18n.Err("assistant-models_launchers.err_api")
	}
	// An anonymous Messages probe also tests launchers, so only a stored provider or
	// preset identifies it as direct API. Anonymous Responses calls are direct API.
	if t.Kind == "" && t.Api == "responses" {
		t.Kind = "api"
	}
	if err := checkAPITransport(t.Kind, t.Api, t.proxy, t.noProxy, strings.TrimSpace(t.Headers) != ""); err != nil {
		return t, err
	}
	// Responses and Chat Completions calls send Bearer alone (ai.respond, ai.chatCompletions), whatever auth says. A
	// client naming no method, no stored provider and no preset gets both headers, as before auth was read.
	t.auth = auth
	if !MessagesAPI(t.Api) {
		t.auth = ProbeAuthBearer
	}
	t.Key = strings.TrimSpace(strings.TrimPrefix(t.Key, "Bearer "))
	if t.Key == "" && t.auth == ProbeAuthAuto {
		t.auth = probeAuthBoth // no key, no header: nothing to find
	}
	if err := checkGateway(t.base); err != nil {
		return t, err
	}
	if err := checkHeaders(t.Headers); err != nil {
		return t, err
	}
	if t.Kind != "api" && strings.TrimSpace(t.Headers) != "" {
		l := proto.ManagedLauncher{Agent: t.Agent, API: t.Api, BaseURL: t.base}
		if !l.CustomHeadersSupported() {
			return t, errRuntimeHeaders
		}
	}
	if t.Api == "chat" || t.Api == "responses" {
		t.base = proto.APIBaseURL(t.base, t.Api)
	} else {
		t.base = strings.TrimRight(strings.TrimSpace(t.base), "/")
	}
	t.sessionID = modelhttp.OpenCodeSessionID("")
	if t.Via != "" {
		t.through = ViaNode{S: c, Machine: t.Via}
	}
	return t, nil
}

// endpoint is <base>/v1/<path>, a base already ending in /v1 or a pasted endpoint path not doubled. A Messages base is
// read as the node hands it to Claude Code (proto.MessagesBaseURL), so a test passes for the address Agents will call.
func (t probeTarget) endpoint(path string) string {
	if MessagesAPI(t.Api) {
		return proto.MessagesBaseURL(t.base) + "/v1/" + path
	}
	base := proto.APIBaseURL(t.base, t.Api)
	if strings.HasSuffix(base, "/v1") {
		return base + "/" + path
	}
	return base + "/v1/" + path
}

// modelsEndpoint keeps discovery separate from the inference protocol. DeepSeek documents /models at the
// official origin, not under its /anthropic Messages base (https://api-docs.deepseek.com/api/list-models/).
// Only its known HTTPS bases qualify; custom gateway prefixes and authorities stay untouched.
func (t probeTarget) modelsEndpoint() string {
	if u, ok := officialDeepSeekURL(t.base); ok {
		u.Path, u.RawPath = "/models", ""
		return u.String()
	}
	return t.endpoint("models")
}

func officialDeepSeekURL(base string) (*url.URL, bool) { return probeutil.OfficialDeepSeekURL(base) }

// send sends one request under t.auth. Under auto it goes with Bearer and, when the gateway refuses the key, once
// more with x-api-key (the body is bytes so it can go twice); t then keeps the header of the request answered, so
// later requests (the next model page) send that one alone. When both are refused, the x-api-key answer stands,
// except a 401 after Bearer's 403: the gateway knew the Bearer key and only forbade something, which says more than a
// header it does not read.
func (t *probeTarget) send(ctx context.Context, method, endpoint string, body []byte) (*http.Response, error) {
	if t.auth != ProbeAuthAuto {
		return t.do(ctx, method, endpoint, body)
	}
	t.auth = ProbeAuthBearer
	res, err := t.do(ctx, method, endpoint, body)
	if err != nil || !t.keyRefused(res) {
		return res, err
	}
	first := res // its body already read into memory by keyRefused
	t.auth = ProbeAuthAPIKey
	res, err = t.do(ctx, method, endpoint, body)
	if err == nil && first.StatusCode == http.StatusForbidden && res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		t.auth = ProbeAuthBearer
		return first, nil
	}
	first.Body.Close()
	return res, err
}

// credentialRefused: the gateway turned the key down, a 401 or a 403 other than Anthropic's region block (which
// comes before the key is looked at, so the other header would fare no better). failure calls it code "auth".
func credentialRefused(status int, raw []byte, anthropic bool) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden && !regionBlocked(raw, anthropic)
}

// keyRefused: res is credentialRefused. A 401 / 403's body is read to tell (which also lets the retry reuse the
// connection) and put back for failure.
func (t probeTarget) keyRefused(res *http.Response) bool {
	if res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(raw))
	return credentialRefused(res.StatusCode, raw, t.atAnthropic())
}

// do sends one request with the custom headers first, then the version and the credential header(s) t.auth names
// (send resolves auto before calling it).
func (t probeTarget) do(ctx context.Context, method, endpoint string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	for _, hd := range parseHeaders(t.Headers) {
		req.Header.Set(hd[0], hd[1])
	}
	modelhttp.SetDefaultUserAgent(req.Header)
	modelhttp.Source{Role: "background"}.ApplyForURL(req.Header, endpoint) // a provider test or model list, no Agent's
	modelhttp.SetOpenCodeSession(req.Header, endpoint, t.sessionID)
	if req.Header.Get("anthropic-version") == "" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	if body != nil {
		req.Header.Set("content-type", "application/json")
		if t.Api == "responses" || t.Api == "chat" {
			req.Header.Set("accept", "text/event-stream")
		}
	}
	if t.Key != "" {
		if t.auth != ProbeAuthBearer {
			req.Header.Set("x-api-key", t.Key)
		}
		if t.auth != ProbeAuthAPIKey {
			req.Header.Set("authorization", "Bearer "+t.Key)
		}
	}
	// A redirect is answered as is, never followed: Go keeps x-api-key and the custom headers on a redirect to another
	// host, and the key must only go to the gateway asked.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if t.through != nil {
		client.Transport = t.through
	} else if transport, err := launcherProxyTransport(t.proxy, t.noProxy); err != nil {
		return nil, err
	} else if transport != nil {
		client.Transport = transport
	}
	return client.Do(req)
}

// parseHeaders reads "Name: value" lines (ANTHROPIC_CUSTOM_HEADERS); lines without a name are skipped.
func parseHeaders(raw string) [][2]string {
	var out [][2]string
	for _, line := range strings.Split(raw, "\n") {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && strings.TrimSpace(name) != "" {
			out = append(out, [2]string{strings.TrimSpace(name), strings.TrimSpace(value)})
		}
	}
	return out
}

// redact takes the key and every header value out of a message about the gateway.
func (t probeTarget) redact(s string) string {
	secrets := []string{t.Key}
	for _, hd := range parseHeaders(t.Headers) {
		secrets = append(secrets, hd[1])
	}
	for _, v := range secrets {
		if v != "" {
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	return s
}

// pt is an assistant-models_probe text in l.
func pt(l i18n.Lang, key string, args ...i18n.Args) string {
	return i18n.T(l, "assistant-models_probe."+key, args...)
}

// ProbeCodeRegionBlocked is the code of a failure that is Anthropic refusing the network's region before looking at
// the key (#4482): no key fixes it, another vendor does.
const ProbeCodeRegionBlocked = "region_blocked"

// failure is what went wrong, said for a person (in ctx's language): the status first, then what the gateway said
// (redacted, clipped); code is set for the failures a client can do more about (probeCodeRegionBlocked).
func (t probeTarget) failure(ctx context.Context, res *http.Response, err error) (msg, code string) {
	l := i18n.From(ctx)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return pt(l, "timeout", i18n.Args{"seconds": int(ProbeTimeout / time.Second)}), "timeout"
		}
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err // the URL is the user's own; the cause is what helps
		}
		return textfmt.Clip(textfmt.OneLine(t.redact(pt(l, "unreachable", i18n.Args{"error": err.Error()}))), 300), ""
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode == http.StatusForbidden && regionBlocked(raw, t.atAnthropic()) {
		// The gateway's own words ("Request not allowed") only mislead here, so they are left out.
		return pt(l, "region_blocked", i18n.Args{"vendors": regionOpenVendors(l)}), ProbeCodeRegionBlocked
	}
	said := gatewayMessage(raw)
	var head string
	if (res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusNotFound) &&
		ai.FailureKindFor(res.StatusCode, raw) == ai.FailureModelUnavailable {
		head = pt(l, "status_model_not_found")
		code = "model_not_found"
	} else {
		switch res.StatusCode {
		case http.StatusUnauthorized:
			head = pt(l, "status_401")
		case http.StatusForbidden:
			head = pt(l, "status_403")
		case http.StatusPaymentRequired:
			head = pt(l, "status_402")
			code = "quota_exhausted"
		case http.StatusNotFound:
			head = pt(l, "status_404")
			code = "not_found"
		case http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType:
			head = pt(l, "status_protocol", i18n.Args{"status": res.StatusCode})
			code = "wrong_protocol"
		case http.StatusTooManyRequests:
			head = pt(l, "status_429")
		default:
			head = pt(l, "status_other", i18n.Args{"status": res.StatusCode})
		}
	}
	if credentialRefused(res.StatusCode, raw, t.atAnthropic()) {
		code = "auth"
	}
	if said != "" {
		head = pt(l, "said", i18n.Args{"head": head, "said": said})
	}
	return textfmt.Clip(textfmt.OneLine(t.redact(head)), 300), code
}

// atAnthropic: the target is Anthropic's own API (not a relay or another vendor).
func (t probeTarget) atAnthropic() bool {
	return proto.AnthropicAPI(t.base)
}

// regionBlocked: a 403 body is Anthropic's region block, {"type":"error","error":{"type":"forbidden","message":
// "Request not allowed"}}, sent before the key is looked at. A key without access is a permission_error with another
// message, and other vendors' 403s say other things, so those keep the plain 403 text. Without the "forbidden" type
// the bare phrase is generic, so it only counts when the target is Anthropic itself (anthropic).
func regionBlocked(raw []byte, anthropic bool) bool {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return false
	}
	typ := strings.ToLower(strings.TrimSpace(body.Error.Type))
	return (typ == "forbidden" || typ == "" && anthropic) &&
		strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(body.Error.Message), "."), "Request not allowed")
}

// regionOpenVendors names, in l, the built-in vendors that open without a VPN or a foreign card where Anthropic says
// no (the presets whose region is not global), in the file's order.
func regionOpenVendors(l i18n.Lang) string {
	var names []string
	for _, pr := range builtinLauncherPresets(l) {
		if i := slices.IndexFunc(BuiltinPresets(), func(b builtinPreset) bool { return b.ID == pr.ID }); i >= 0 && BuiltinPresets()[i].Region != "global" {
			names = append(names, pr.DisplayName)
		}
	}
	return strings.Join(names, pt(l, "list_sep"))
}

func gatewayMessage(raw []byte) string { return probeutil.GatewayMessage(raw) }

// ProviderTest sends a short request using the configured protocol.
func (c *Component) ProviderTest(ctx context.Context, in ProbeInput) map[string]any {
	if in.Kind == proto.KindFallback {
		return c.testFallbackProvider(ctx, in, nil)
	}
	if in.Name != "" {
		if l, ok := c.ManagedNamed(ctx, in.Name); ok && l.Kind == proto.KindFallback {
			return c.testFallbackProvider(ctx, in, &l)
		}
	}
	out := map[string]any{"ok": false, "ms": 0, "model": in.Model}
	t, err := c.ProbeTarget(ctx, in)
	if err != nil {
		out["error"] = i18n.Localize(err, i18n.From(ctx))
		return out
	}
	if warning := claudeAPIWarning(i18n.From(ctx), t.base, t.model); warning != "" {
		out["api_warning"] = warning
	}
	if t.chatAlias != nil && t.Api == "chat" {
		model, err := resolveAPITierAlias(*t.chatAlias, t.model)
		if err != nil {
			out["error"] = i18n.Localize(err, i18n.From(ctx))
			return out
		}
		t.model = model
	}
	if t.Api == "chat" {
		t.effort = ai.ChatEffortForModel(t.models, t.model, t.effort)
	} else if MessagesAPI(t.Api) {
		t.effort = ai.MessagesEffortForModel(t.models, t.model, t.effort)
	}
	t.effort = ai.ConnectionReasoningEffort(t.base, t.Api, t.model, t.effort)
	if out["model"] = t.model; t.model == "" {
		out["error"] = i18n.T(i18n.From(ctx), "assistant-models_launchers.err_model_required")
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	path := "messages"
	payload := map[string]any{"model": t.model, "max_tokens": 1,
		"messages": []any{map[string]any{"role": "user", "content": "ping"}}}
	if t.Api == "responses" {
		path = "responses"
		// The same shape as the real calls (ai.respond: the system prompt as a developer message), so a key that
		// passes is one those calls work with.
		payload = map[string]any{"model": t.model, "input": []any{map[string]any{"role": "developer", "content": "Reply in one word."},
			map[string]any{"role": "user", "content": "ping"}}, "stream": true, "store": false}
	} else if t.Api == "chat" {
		path = "chat/completions"
		payload = map[string]any{"model": t.model, "messages": []any{map[string]any{"role": "user", "content": "ping"}}, "stream": true, "max_tokens": 256}
	}
	if t.Api == "chat" && ai.OmitChatEffort(t.base, t.Key, t.model, t.Via, t.effort) {
		t.effort = ""
	} else if MessagesAPI(t.Api) && ai.OmitMessagesEffort(proto.MessagesBaseURL(t.base), t.Key, t.model, t.Via, t.effort) {
		t.effort = ""
	}
	if !ai.ApplyReasoningEffort(payload, t.Api, t.model, t.effort) {
		out["error"] = i18n.T(i18n.From(ctx), "assistant-models.err_effort_unsupported")
		out["code"] = "unsupported_effort"
		return out
	}
	started := time.Now()
	auto := t.auth == ProbeAuthAuto
	var res *http.Response
	renamedTokens, droppedEffort := false, false
	// A compatibility attempt changes the rejected request; X-Should-Retry: false only suppresses resending it unchanged.
	for {
		body, _ := json.Marshal(payload)
		res, err = t.send(ctx, http.MethodPost, t.endpoint(path), body)
		if err != nil || res.StatusCode != http.StatusBadRequest || (t.Api != "chat" && t.Api != "responses" && !MessagesAPI(t.Api)) {
			break
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, 4096))
		res.Body.Close()
		if t.Api == "responses" {
			if readErr == nil && ctx.Err() == nil && ai.ResponsesRejectsOff(raw, t.effort) {
				delete(payload, "reasoning")
				t.effort = ""
				continue
			}
			res.Body = io.NopCloser(bytes.NewReader(raw))
			break
		}
		// Recognized machine codes win over compatibility wording and keep their original response for failure().
		if ai.HasRecognizedErrorCode(raw) {
			res.Body = io.NopCloser(bytes.NewReader(raw))
			break
		}
		if MessagesAPI(t.Api) {
			if readErr == nil && !droppedEffort && (payload["thinking"] != nil || payload["output_config"] != nil) {
				if rejected, fieldOnly := ai.MessagesRejectsEffort(raw); rejected {
					ai.RememberMessagesEffortRejection(proto.MessagesBaseURL(t.base), t.Key, t.model, t.Via, t.effort, fieldOnly)
					droppedEffort = true
					delete(payload, "thinking")
					delete(payload, "output_config")
					t.effort = "" // the answer did not verify the requested effort
					c.host.Logf("assistant: messages connection test: gateway rejected thinking/output_config; retrying once without it")
					continue
				}
			}
			res.Body = io.NopCloser(bytes.NewReader(raw))
			break
		}
		fieldRejected := ai.ChatRejectsReasoningEffort(raw)
		offValueRejected := !fieldRejected && ai.ChatNoThinking(t.effort) && ai.ChatRejectsNoEffortValue(raw)
		if readErr == nil && !droppedEffort && payload["reasoning_effort"] != nil && (fieldRejected || offValueRejected) {
			ai.RememberChatEffortRejection(t.base, t.Key, t.model, t.Via, offValueRejected)
			droppedEffort = true
			delete(payload, "reasoning_effort")
			t.effort = "" // the answer did not verify the requested effort
			c.host.Logf("assistant: chat connection test: gateway rejected reasoning_effort; retrying once without it")
			continue
		}
		if readErr == nil && !renamedTokens && payload["max_tokens"] != nil && ai.ChatRequiresCompletionTokens(raw) {
			renamedTokens = true
			delete(payload, "max_tokens")
			payload["max_completion_tokens"] = 256
			continue
		}
		res.Body = io.NopCloser(bytes.NewReader(raw))
		break
	}
	if err != nil || res.StatusCode/100 != 2 {
		msg, code := t.failure(ctx, res, err)
		out["error"] = msg
		if code != "" {
			out["code"] = code
		}
	} else if t.Api == "responses" || t.Api == "chat" {
		if t.Api == "chat" {
			out["ok"] = chatProbeCompleted(res.Body)
		} else {
			out["ok"] = ResponsesProbeCompleted(res.Body)
		}
		if out["ok"] == false {
			if ctx.Err() != nil {
				out["error"], _ = t.failure(ctx, nil, ctx.Err())
			} else {
				out["error"] = pt(i18n.From(ctx), "response_unfinished")
			}
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		out["ok"] = true
	}
	if res != nil {
		res.Body.Close()
	}
	if out["ok"] == true && auto {
		out["auth"] = t.auth // the header the gateway took
	}
	if out["ok"] == true {
		out["effort"] = t.effort
	}
	out["ms"] = int(time.Since(started).Milliseconds())
	return out
}

// ResponsesProbeCompleted requires the same terminal event as the runtime, within the response budget, reading the
// stream's events the way the runtime does (ai.SSEEvents).
func ResponsesProbeCompleted(body io.Reader) bool {
	completed := false
	err := ai.SSEEvents(io.LimitReader(body, 8<<20), func(data string) bool {
		var event struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(data), &event) != nil {
			return false
		}
		switch event.Type {
		case "response.completed":
			completed = true
			return true
		case "response.failed", "response.incomplete", "error":
			return true
		}
		return false
	})
	return err == nil && completed
}

// chatProbeCompleted follows the first choice to a terminal event, including errors after its finish reason.
func chatProbeCompleted(body io.Reader) bool {
	sc := bufio.NewScanner(io.LimitReader(body, 8<<20))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	finished, hasText := false, false
	var lines []string
	// An SSE event can span several data lines. A terminal result returns stop=true.
	consume := func() (stop, success bool) {
		if len(lines) == 0 {
			return false, false
		}
		data := strings.Join(lines, "\n")
		lines = nil
		if strings.TrimSpace(data) == "[DONE]" {
			return true, hasText
		}
		var event struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Index        int    `json:"index"`
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
					Refusal string `json:"refusal"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &event) != nil || len(event.Error) > 0 && string(event.Error) != "null" {
			return true, false
		}
		for _, choice := range event.Choices {
			if choice.Index != 0 {
				continue
			}
			if choice.FinishReason == "content_filter" || choice.Delta.Refusal != "" {
				return true, false
			}
			hasText = hasText || strings.TrimSpace(choice.Delta.Content) != ""
			finished = finished || choice.FinishReason != ""
		}
		return false, false
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if stop, success := consume(); stop {
				return success
			}
			continue
		}
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			lines = append(lines, strings.TrimPrefix(data, " "))
		}
	}
	if sc.Err() != nil {
		return false
	}
	if stop, success := consume(); stop {
		return success
	}
	return hasText && finished
}

// ProviderDiscover reads the provider's model-list endpoint and, when the gateway has one, its capability report
// (applyCapabilities), its models filled in from the catalog.
func (c *Component) ProviderDiscover(ctx context.Context, in ProbeInput) map[string]any {
	t, err := c.ProbeTarget(ctx, in)
	if err != nil {
		return map[string]any{"models": []proto.ProviderModel{}, "error": i18n.Localize(err, i18n.From(ctx))}
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	out := discoverProviderModels(ctx, t, true)
	if t.storedRefresh && out["error"] == nil {
		if ids := staleFalseImageInputIDs(t.models, out["models"].([]proto.ProviderModel)); len(ids) > 0 {
			c.promoteStoredImageInput(ctx, in.Name, t.storedBase, ids)
		}
	}
	return out
}

// The wizard also asks for protocol capabilities. Catalog sync uses the model endpoint itself as evidence that an
// ID is listed, regardless of whether the optional capability endpoint advertises it for this protocol.
func discoverProviderModels(ctx context.Context, t probeTarget, capabilities bool) map[string]any {
	models := []proto.ProviderModel{}
	guessed := map[string]bool{} // models whose "no thinking level" is only a guess (guessNoEffort)
	enriched := func() []proto.ProviderModel {
		out := make([]proto.ProviderModel, len(models))
		for i, m := range models {
			if guessed[m.ID] {
				m = guessNoEffort(m)
			}
			out[i] = enrichDiscoveredModel(m)
		}
		return out
	}
	fail := func(msg string) map[string]any { return map[string]any{"models": enriched(), "error": msg} }
	// failed is fail with what failure says, and its code when it has one
	failed := func(res *http.Response, err error) map[string]any {
		msg, code := t.failure(ctx, res, err)
		if err == nil && res != nil && res.StatusCode == http.StatusNotFound {
			msg = pt(i18n.From(ctx), "models_not_found")
			code = "not_found" // a model-list endpoint is missing, not the model used by a connection test
		}
		out := fail(msg)
		if code != "" {
			out["code"] = code
		}
		return out
	}
	const maxPages = 100
	seenModels := map[string]int{}
	seenCursors := map[string]bool{}
	query := url.Values{}
	modelsEndpoint := t.modelsEndpoint()
	remaining := int64(16 << 20) // across pages for a background sync, in addition to the per-page limit
	for page := 0; page < maxPages; page++ {
		endpoint := modelsEndpoint
		if len(query) > 0 {
			endpoint += "?" + query.Encode()
		}
		res, err := t.send(ctx, http.MethodGet, endpoint, nil)
		if err != nil || res.StatusCode/100 != 2 {
			out := failed(res, err)
			if res != nil {
				res.Body.Close()
			}
			return out
		}
		limit := int64(8 << 20)
		if !capabilities {
			limit = min(limit, remaining)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		res.Body.Close()
		if err != nil {
			return failed(nil, err)
		}
		if int64(len(raw)) > limit || res.StatusCode == http.StatusPartialContent || res.Header.Get("Content-Range") != "" {
			return fail(pt(i18n.From(ctx), "models_pagination"))
		}
		remaining -= int64(len(raw))
		listed, guesses, ok := parseModelsList(raw)
		maps.Copy(guessed, guesses)
		if !ok {
			return fail(pt(i18n.From(ctx), "models_unreadable"))
		}
		for _, m := range listed {
			if i, ok := seenModels[m.ID]; ok {
				models[i] = mergeDiscoveredMetadata(models[i], m)
			} else {
				seenModels[m.ID] = len(models)
				models = append(models, m)
			}
		}
		nextQuery, errKey, hasMore := probeutil.NextModelsPageQuery(modelsEndpoint, raw)
		if errKey != "" {
			return fail(pt(i18n.From(ctx), errKey))
		}
		if !hasMore {
			if capabilities {
				models = t.applyCapabilities(ctx, models, guessed)
			}
			// no auth: a model list may answer without looking at the key, so only the test says what a launch needs
			return map[string]any{"models": enriched()}
		}
		query = nextQuery
		cursor := query.Encode()
		if seenCursors[cursor] {
			return fail(pt(i18n.From(ctx), "models_pagination"))
		}
		seenCursors[cursor] = true
	}
	return fail(pt(i18n.From(ctx), "models_pagination"))
}

// mergeDiscoveredMetadata keeps the first value and fills gaps from a repeated model.
func mergeDiscoveredMetadata(first, next proto.ProviderModel) proto.ProviderModel {
	if first.OwnedBy == "" {
		first.OwnedBy = next.OwnedBy
	}
	if first.Name == "" {
		first.Name = next.Name
	}
	if first.ContextWindow == 0 {
		first.ContextWindow = next.ContextWindow
	}
	return mergeModelMeta(first, next)
}

// enrichDiscoveredModel prefers an exact catalog window and keeps the server's other metadata.
// A window inherited from an earlier generation only fills a gap; a window the server reported wins, and so do the
// thinking levels it reported (settleDiscoveredEfforts), its output limit and what it takes.
func enrichDiscoveredModel(m proto.ProviderModel) proto.ProviderModel {
	m = settleDiscoveredEfforts(m)
	if c, ok := CatalogModel(m.ID); ok && c.InheritedFrom == "" && c.ContextWindow > 0 {
		m.ContextWindow = c.ContextWindow
	}
	return EnrichModel(m)
}

// parseModelsList reads the three shapes of a model list (cindy's parseModelsListResponse): {"data":[…]},
// {"models":[…]} and a bare array, of objects or of id strings; duplicates dropped, order kept, and entries the list
// marks as no chat model left out. An object's other metadata is read in the gateway's own words (readModelMeta),
// which enrichDiscoveredModel settles.
func parseModelsList(raw []byte) (models []proto.ProviderModel, guessed map[string]bool, ok bool) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		var wrapped struct {
			Data   []json.RawMessage `json:"data"`
			Models []json.RawMessage `json:"models"`
		}
		if json.Unmarshal(raw, &wrapped) != nil {
			return nil, nil, false
		}
		switch {
		case wrapped.Data != nil:
			list = wrapped.Data
		case wrapped.Models != nil:
			list = wrapped.Models
		default:
			return nil, nil, false
		}
	}
	var out []proto.ProviderModel
	seen := map[string]int{}
	for _, item := range list {
		var m proto.ProviderModel
		var id string
		if json.Unmarshal(item, &id) != nil {
			var fields map[string]json.RawMessage
			if json.Unmarshal(item, &fields) != nil {
				continue
			}
			id = cmp.Or(rawString(fields["id"]), rawString(fields["slug"]), rawString(fields["key"]), rawString(fields["model_name"]),
				rawString(fields["model_id"]))
			if id == "" {
				continue
			}
			if m.Name = cmp.Or(rawString(fields["display_name"]), rawString(fields["name"])); m.Name == id {
				m.Name = ""
			}
			m.OwnedBy = discoveredOwner(fields["owned_by"])
			m.ContextWindow = firstTokens(fields["max_model_len"], fields["context_length"], fields["context_window"],
				fields["max_context_length"], fields["max_input_tokens"])
			chat, guess := readModelMeta(fields, &m)
			if !chat {
				continue
			}
			if guess {
				if guessed == nil {
					guessed = map[string]bool{}
				}
				guessed[strings.TrimSpace(id)] = true
			}
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		m.ID = id
		if i, ok := seen[id]; ok {
			out[i] = mergeDiscoveredMetadata(out[i], m)
			continue
		}
		seen[id] = len(out)
		out = append(out, m)
	}
	return out, guessed, true
}

func (c *Component) ProviderProbeRoutes() {
	c.host.Handle("POST /api/v1/launchers/api-risk", c.apiRiskRoute())
	c.host.Handle("POST /api/v1/launchers/test", c.probeRoute(c.ProviderTest))
	c.host.Handle("POST /api/v1/launchers/discover", c.probeRoute(c.ProviderDiscover))
}

func (c *Component) testFallbackProvider(ctx context.Context, in ProbeInput, saved *StoredLauncher) map[string]any {
	savedName := ""
	if saved != nil {
		savedName = saved.Name
	}
	targets, err := fallback.ResolveDraftTargets(managedLaunchersOf(c.StoredLaunchers(ctx)), in.Name, in.Model, derefString(in.Effort), in.Fallbacks, savedName)
	if err != nil {
		return map[string]any{"ok": false, "ms": 0, "kind": proto.KindFallback, "error": i18n.Localize(err, i18n.From(ctx))}
	}
	return fallback.TestChain(ctx, targets, func(t proto.FallbackTarget) map[string]any {
		if name, isLauncher := strings.CutPrefix(t.Provider, "launcher."); isLauncher {
			if sl, ok := c.ManagedNamed(ctx, name); ok && (sl.Kind == "api" || (MessagesAPI(sl.API) && sl.LaunchBaseURL() != "")) {
				var eff *string
				if t.Effort != "" {
					e := t.Effort
					eff = &e
				}
				return c.ProviderTest(ctx, ProbeInput{Name: name, Model: t.Model, Effort: eff})
			}
		}
		subKind := "launcher"
		if strings.HasPrefix(t.Provider, "legacy.") {
			subKind = "api"
		}
		_, chk, cerr := c.CheckModelProvider(ctx, ModelProvider{ID: t.Provider, Kind: subKind, Model: t.Model, Effort: t.Effort}, "", "")
		if cerr != nil {
			return map[string]any{"ok": false, "ms": 0, "error": i18n.Localize(cerr, i18n.From(ctx))}
		}
		return map[string]any{"ok": chk.OK, "ms": chk.Millis, "model": cmp.Or(chk.Model, t.Model), "error": chk.Error}
	})
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// probeRoute is a test / discover handler: the request is a probeInput, the answer always 200 with ok / error inside.
func (c *Component) probeRoute(run func(context.Context, ProbeInput) map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in ProbeInput
		if err := decodeBody(w, r, &in, 1<<20); err != nil {
			writeBodyErr(w, err, i18n.Err("assistant-models_probe.err_bad_request"))
			return
		}
		// the answers' texts read in the request's language, else the user's (failure, providerTest)
		apierr.WriteJSON(w, run(i18n.With(r.Context(), c.RequestCtxLang(r.Context())), in))
	}
}
