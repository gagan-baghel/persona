package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Lark token providers (docs/extensions/lark-token-providers.md): an app whose token source is an extension's
// lark_token_providers contribution has its tenant token, its users' tokens and its long connection's address asked
// of that program, here and nowhere else, and the hub never reads or sends the app's secret. What is asked and answered
// (access tokens, refresh tokens, authorization codes, code verifiers, redirect URIs) is never logged, put in an error,
// an audit detail or an event; the audit records only the app, the call and its result.

var (
	// larkTokenCallTimeout bounds one lark_tokens call.
	larkTokenCallTimeout = 15 * time.Second
	// larkTokenCallsMost calls per provider per larkTokenWindow; more are refused before reaching it.
	larkTokenCallsMost = 120
	larkTokenWindow    = time.Minute
)

// The most of a provider's answer the manager takes, the same as protocol.schema.json's.
const (
	larkTokenMost    = 16384
	larkScopeMost    = 8192
	larkEndpointMost = 4096
	larkTokenWhyMost = 200
)

// The audit's words for the calls.
const (
	larkCallTenant      = "tenant"
	larkCallUserCode    = "user_code"
	larkCallUserRefresh = "user_refresh"
	larkCallEndpoint    = "endpoint"
)

// larkTokenError is why a provider gave no token. Code is for callers: no_provider (the setting names no contribution
// that is on), provider_off (its program is not running), wrong_kind (it does not supply the app's cloud),
// rate_limited, invalid_grant (the code or refresh token is no longer valid: authorize again), refused, unavailable,
// failed, too_long, bad_answer. The words read in the asker's language and never hold a token, a code or a refresh
// token.
type larkTokenError struct {
	Code string
	// RetryAfter is the provider's own wait for rate_limited, in seconds (0: unknown).
	RetryAfter float64
	err        error
}

// Error is the error's words; one made with only a Code (a test's) is its code.
func (e *larkTokenError) Error() string {
	if e.err == nil {
		return e.Code
	}
	return e.err.Error()
}

func (e *larkTokenError) Unwrap() error { return e.err }

// FinalToken says asking the provider again in a moment cannot change the answer: none is set up or on for the app,
// it refused, its answer was unusable, or the hub's own rate limit stopped the call. The bot's client then stops
// instead of retrying (feishubot finalTokenError); a timeout, an unavailable provider or a failure may pass.
func (e *larkTokenError) FinalToken() bool {
	switch e.Code {
	case "no_provider", "wrong_kind", "refused", "invalid_grant", "too_long", "bad_answer", "rate_limited":
		return true
	}
	return false
}

// Text is the error in l.
func (e *larkTokenError) Text(l i18n.Lang) string {
	if e.err == nil {
		return e.Code
	}
	return i18n.Localize(e.err, l)
}

func larkTokenErr(code string, args i18n.Args) *larkTokenError {
	return &larkTokenError{Code: code, err: i18n.Err("hub-extension_lark_tokens."+code, args)}
}

// larkTokenKind is the cloud of an app's domain ("", "feishu", "lark" or a URL): lark for Lark's, feishu for
// Feishu's and a private deployment's.
func larkTokenKind(domain string) string {
	if botcard.ResolveDomain(domain) == botcard.DomainLark {
		return string(wire.LarkTokenKindLark)
	}
	return string(wire.LarkTokenKindFeishu)
}

// larkTokenProviders are the contributions that are on and supply kind's apps ("" every kind), for the settings.
func (h *Manager) larkTokenProviders(kind string) []extension.LarkTokenProvider {
	if !h.startedNow() || h.extensions == nil {
		return nil
	}
	return h.extensions.reg.LarkTokenProviders(kind)
}

// larkTokenUnready is why no provider can be asked now: none is named, or the manager is not running extensions.
func (h *Manager) larkTokenUnready(provider string) *larkTokenError {
	if provider == "" {
		return larkTokenNoneNamed()
	}
	if !h.startedNow() || h.extensions == nil {
		return larkTokenErr("provider_off", i18n.Args{"provider": provider})
	}
	return nil
}

// larkTokenNoneNamed is no_provider for a setting that names no provider. Only manager.json can: its token_source is
// not valid (checkTokenSource) or it lacks token_provider. The words say where to fix it rather than naming an empty
// extension.
func larkTokenNoneNamed() *larkTokenError {
	return &larkTokenError{Code: "no_provider", err: i18n.Err("hub-extension_lark_tokens.no_provider_named")}
}

// larkTenantToken is a tenant access token of the app appID on domain from provider ("<extension>/<contribution>").
// Errors are *larkTokenError.
func (h *Manager) larkTenantToken(ctx context.Context, provider, appID, domain string) (wire.LarkTenantTokenResult, error) {
	if err := h.larkTokenUnready(provider); err != nil {
		return wire.LarkTenantTokenResult{}, err
	}
	ps := h.extensions
	return larkTokenCall(ctx, ps, extwire.LarkTokensTenantMethod, provider, appID, domain, larkCallTenant, nil,
		func(contribution string) wire.LarkTenantTokenParams {
			return wire.LarkTenantTokenParams{Contribution: contribution, AppID: wire.LarkAppID(appID), Domain: botcard.ResolveDomain(domain)}
		},
		func(name string, r wire.LarkTenantTokenResult) *larkTokenError {
			return checkLarkAccessToken(name, r.AccessToken, r.ExpiresIn)
		})
}

// larkUserToken trades p's authorization code or refresh token for the user's token from provider; p.Contribution is
// filled in here, p.Domain resolved. It is never retried: the platform rotates refresh tokens. Errors are
// *larkTokenError.
func (h *Manager) larkUserToken(ctx context.Context, provider string, p wire.LarkUserTokenParams) (wire.LarkUserTokenResult, error) {
	if err := h.larkTokenUnready(provider); err != nil {
		return wire.LarkUserTokenResult{}, err
	}
	call := larkCallUserCode
	switch p.GrantType {
	case wire.LarkUserGrantTypeAuthorizationCode:
		if p.Code == "" {
			return wire.LarkUserTokenResult{}, larkTokenErr("failed", i18n.Args{"provider": provider, "why": "no authorization code"})
		}
	case wire.LarkUserGrantTypeRefreshToken:
		call = larkCallUserRefresh
		if p.RefreshToken == "" {
			return wire.LarkUserTokenResult{}, larkTokenErr("failed", i18n.Args{"provider": provider, "why": "no refresh token"})
		}
	default:
		return wire.LarkUserTokenResult{}, larkTokenErr("failed", i18n.Args{"provider": provider, "why": "unknown grant type"})
	}
	sent := []string{p.Code, p.CodeVerifier, p.RefreshToken, p.RedirectUri}
	return larkTokenCall(ctx, h.extensions, extwire.LarkTokensUserMethod, provider, string(p.AppID), p.Domain, call, sent,
		func(contribution string) wire.LarkUserTokenParams {
			q := p
			q.Contribution, q.Domain = contribution, botcard.ResolveDomain(p.Domain)
			return q
		},
		func(name string, r wire.LarkUserTokenResult) *larkTokenError {
			if e := checkLarkAccessToken(name, r.AccessToken, r.ExpiresIn); e != nil {
				return e
			}
			switch {
			case len(r.RefreshToken) > larkTokenMost || len(r.Scope) > larkScopeMost || len(r.TokenType) > 32:
				return larkTokenErr("too_long", i18n.Args{"provider": name})
			case r.RefreshToken != "" && !tokenText(r.RefreshToken):
				return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "the refresh token has spaces or control characters"})
			case r.RefreshTokenExpiresIn < 0:
				return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "a negative refresh_token_expires_in"})
			case strings.ContainsFunc(r.Scope+string(r.TokenType), unicode.IsControl):
				return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "control characters in scope or token_type"})
			}
			return nil
		})
}

// larkEndpoint is the address of the app's event long connection, and the client settings that came with it, from
// provider. Errors are *larkTokenError.
func (h *Manager) larkEndpoint(ctx context.Context, provider, appID, domain string) (wire.LarkEndpointResult, error) {
	if err := h.larkTokenUnready(provider); err != nil {
		return wire.LarkEndpointResult{}, err
	}
	base := botcard.ResolveDomain(domain)
	return larkTokenCall(ctx, h.extensions, extwire.LarkTokensEndpointMethod, provider, appID, domain, larkCallEndpoint, nil,
		func(contribution string) wire.LarkEndpointParams {
			return wire.LarkEndpointParams{Contribution: contribution, AppID: wire.LarkAppID(appID), Domain: base}
		},
		func(name string, r wire.LarkEndpointResult) *larkTokenError {
			if len(r.URL) > larkEndpointMost {
				return larkTokenErr("too_long", i18n.Args{"provider": name})
			}
			u, err := url.Parse(r.URL)
			// ws:// only for an app whose platform itself is plain http (a test's or a private deployment's).
			ok := err == nil && u.Host != "" && !strings.ContainsFunc(r.URL, unicode.IsSpace) &&
				(u.Scheme == "wss" || (u.Scheme == "ws" && strings.HasPrefix(base, "http://")))
			if !ok {
				return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "the address is not a wss:// URL"})
			}
			return nil
		})
}

// checkLarkAccessToken holds an answer's access token and lifetime to the protocol.
func checkLarkAccessToken(name, token string, expiresIn int) *larkTokenError {
	switch {
	case token == "":
		return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "no access token"})
	case len(token) > larkTokenMost:
		return larkTokenErr("too_long", i18n.Args{"provider": name})
	case !tokenText(token):
		return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "the access token has spaces or control characters"})
	case expiresIn < 1:
		return larkTokenErr("bad_answer", i18n.Args{"provider": name, "why": "expires_in is not a positive number of seconds"})
	}
	return nil
}

// tokenText is a token that goes into an Authorization header as it is: no spaces, no control characters.
func tokenText(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// larkTokenProvider is the provider a setting names when it supplies domain's apps, and its running program.
func (ps *extensions) larkTokenProvider(id, domain string) (extension.LarkTokenProvider, *hubExtension, *larkTokenError) {
	if id == "" {
		return extension.LarkTokenProvider{}, nil, larkTokenNoneNamed()
	}
	prov, ok := ps.reg.LarkTokenProviderFor(id)
	if !ok {
		return extension.LarkTokenProvider{}, nil, larkTokenErr("no_provider", i18n.Args{"provider": id})
	}
	if kind := larkTokenKind(domain); !prov.Supplies(kind) {
		return prov, nil, larkTokenErr("wrong_kind", i18n.Args{"provider": prov.Name(), "kind": kind})
	}
	hp := ps.get(prov.Extension())
	if hp == nil || hp.proc == nil {
		return prov, nil, larkTokenErr("provider_off", i18n.Args{"provider": prov.Name()})
	}
	return prov, hp, nil
}

// larkTokenCall makes one lark_tokens call of the provider id names for the app appID on domain: the lookup, the rate
// limit, the timeout, the answer's checks (check), the audit row and the log line. call is the audit's word for it;
// sent are the request's sensitive values, which a provider's words in an error never repeat.
func larkTokenCall[P, R any](ctx context.Context, ps *extensions, m buswire.Method[P, R], id, appID, domain, call string,
	sent []string, params func(contribution string) P, check func(name string, r R) *larkTokenError) (R, error) {
	var zero R
	prov, hp, perr := ps.larkTokenProvider(id, domain)
	audited := prov.Extension()
	if audited == "" {
		audited, _, _ = strings.Cut(id, "/")
	}
	fail := func(e *larkTokenError) (R, error) {
		if audited != "" && ps.h != nil {
			ps.h.audit(ctx, audited, "lark_token_failed", "settings", map[string]any{"app_id": appID, "call": call, "result": e.Code})
		}
		ps.logf("plugin %s: %s for app %s: %s", audited, m.Name, appID, e.Code)
		return zero, e
	}
	if perr != nil {
		return fail(perr)
	}
	if !ps.larkTokens.allow(prov.Extension()) {
		return fail(larkTokenErr("rate_limited", i18n.Args{"provider": prov.Name()}))
	}
	cctx, cancel := context.WithTimeout(ctx, larkTokenCallTimeout)
	defer cancel()
	res, err := buswire.Call(cctx, hp.proc, m, params(prov.Contribution()))
	if err != nil {
		return fail(larkProviderError(prov, err, cctx.Err() != nil && ctx.Err() == nil, sent))
	}
	if e := check(prov.Name(), res); e != nil {
		return fail(e)
	}
	if ps.h != nil {
		ps.h.audit(ctx, prov.Extension(), "lark_token_issued", "settings", map[string]any{"app_id": appID, "call": call, "result": "ok"})
	}
	ps.logf("plugin %s: %s for app %s: ok", prov.Extension(), m.Name, appID)
	return res, nil
}

// larkProviderError is a provider's failure as a larkTokenError: its code when it is one the protocol names, its words
// (one line, clipped, every sent value taken out) otherwise. timedOut: the call ran out of larkTokenCallTimeout.
func larkProviderError(prov extension.LarkTokenProvider, err error, timedOut bool, sent []string) *larkTokenError {
	args := i18n.Args{"provider": prov.Name()}
	if timedOut {
		args["why"] = "no answer in " + larkTokenCallTimeout.String()
		return larkTokenErr("failed", args)
	}
	var re *rpc.Error
	if !errors.As(err, &re) {
		args["why"] = larkProviderWords(err.Error(), sent)
		return larkTokenErr("failed", args)
	}
	switch re.Code {
	case "invalid_grant":
		return larkTokenErr("invalid_grant", args)
	case "rate_limited":
		e := larkTokenErr("rate_limited", args)
		var d struct {
			RetryAfter float64 `json:"retry_after"`
		}
		if json.Unmarshal(re.Data, &d) == nil && d.RetryAfter > 0 {
			e.RetryAfter = d.RetryAfter
		}
		return e
	case "refused", "unavailable":
		args["why"] = larkProviderWords(re.Message, sent)
		return larkTokenErr(re.Code, args)
	case extension.CodeUnknownMethod, extension.CodeNoContribution:
		args["why"] = "it does not supply tokens (an older version?)"
		return larkTokenErr("failed", args)
	}
	args["why"] = larkProviderWords(re.Message, sent)
	return larkTokenErr("failed", args)
}

// larkProviderWords is a provider's message on one line, clipped, with every value the request carried (an
// authorization code, a code verifier, a refresh token, a redirect URI) taken out first.
func larkProviderWords(s string, sent []string) string {
	for _, v := range sent {
		if v != "" {
			s = strings.ReplaceAll(s, v, "…")
		}
	}
	return providerWords(s, larkTokenWhyMost)
}
