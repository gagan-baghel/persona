package httpauth

import (
	"context"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	loopbackCallbackMaxParamLen = 4096
	loopbackCallbackTimeout     = 70 * time.Second
)

func LoopbackCallback(w http.ResponseWriter, r *http.Request, lang i18n.Lang, directLoopback bool,
	dispatch func(context.Context, extwire.LoopbackAuthCallbackParams) extwire.LoopbackAuthOutcome) {
	setLoopbackCallbackHeaders(w)
	if !directLoopback || r.TLS != nil {
		writeLoopbackCallbackHTML(w, http.StatusForbidden, lang, "hub-extension_auth.loopback_cb_forbidden_title", "hub-extension_auth.loopback_cb_forbidden_body")
		return
	}
	if _, ok := extwire.LoopbackOriginFromHost(r.Host); !ok {
		writeLoopbackCallbackHTML(w, http.StatusForbidden, lang, "hub-extension_auth.loopback_cb_forbidden_title", "hub-extension_auth.loopback_cb_forbidden_body")
		return
	}
	token := r.PathValue("token")
	if !extwire.ValidLoopbackToken(token) {
		writeLoopbackCallbackHTML(w, http.StatusGone, lang, "hub-extension_auth.loopback_cb_expired_title", "hub-extension_auth.loopback_cb_expired_body")
		return
	}
	finishOAuthCallback(w, r, lang, token, dispatch)
}

// OAuthCallback receives a fixed-path browser callback; state selects its one-time session.
func OAuthCallback(w http.ResponseWriter, r *http.Request, lang i18n.Lang, dispatch func(context.Context, extwire.LoopbackAuthCallbackParams) extwire.LoopbackAuthOutcome) {
	setLoopbackCallbackHeaders(w)
	state := r.URL.Query().Get("state")
	if !extwire.ValidLoopbackToken(state) {
		writeLoopbackCallbackHTML(w, http.StatusGone, lang, "hub-extension_auth.loopback_cb_expired_title", "hub-extension_auth.loopback_cb_expired_body")
		return
	}
	finishOAuthCallback(w, r, lang, state, dispatch)
}

func finishOAuthCallback(w http.ResponseWriter, r *http.Request, lang i18n.Lang, token string, dispatch func(context.Context, extwire.LoopbackAuthCallbackParams) extwire.LoopbackAuthOutcome) {
	q := r.URL.Query()
	code := q.Get("code")
	state := q.Get("state")
	errCode := q.Get("error")
	if len(code) > loopbackCallbackMaxParamLen || len(state) > loopbackCallbackMaxParamLen || len(errCode) > loopbackCallbackMaxParamLen {
		writeLoopbackCallbackHTML(w, http.StatusBadRequest, lang, "hub-extension_auth.loopback_cb_failed_title", "hub-extension_auth.loopback_cb_failed_body")
		return
	}
	params := extwire.LoopbackAuthCallbackParams{
		Token:       token,
		Code:        strings.TrimSpace(code),
		State:       wire.AuthPromptState(strings.TrimSpace(state)),
		ErrorReason: strings.TrimSpace(errCode),
	}
	ctx, cancel := context.WithTimeout(r.Context(), loopbackCallbackTimeout)
	defer cancel()
	outcome := dispatch(ctx, params)
	switch outcome {
	case extwire.LoopbackOutcomeCompleted:
		writeLoopbackCallbackHTML(w, http.StatusOK, lang, "hub-extension_auth.loopback_cb_done_title", "hub-extension_auth.loopback_cb_done_body")
	case extwire.LoopbackOutcomeNextStep:
		writeLoopbackCallbackHTML(w, http.StatusOK, lang, "hub-extension_auth.loopback_cb_next_title", "hub-extension_auth.loopback_cb_next_body")
	case extwire.LoopbackOutcomeOAuthError:
		writeLoopbackCallbackHTML(w, http.StatusBadRequest, lang, "hub-extension_auth.loopback_cb_denied_title", "hub-extension_auth.loopback_cb_denied_body")
	case extwire.LoopbackOutcomeStateMismatch:
		writeLoopbackCallbackHTML(w, http.StatusBadRequest, lang, "hub-extension_auth.loopback_cb_state_title", "hub-extension_auth.loopback_cb_state_body")
	case extwire.LoopbackOutcomeInvalidOrExpired:
		writeLoopbackCallbackHTML(w, http.StatusGone, lang, "hub-extension_auth.loopback_cb_expired_title", "hub-extension_auth.loopback_cb_expired_body")
	default:
		writeLoopbackCallbackHTML(w, http.StatusBadGateway, lang, "hub-extension_auth.loopback_cb_failed_title", "hub-extension_auth.loopback_cb_failed_body")
	}
}

func setLoopbackCallbackHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

func writeLoopbackCallbackHTML(w http.ResponseWriter, status int, lang i18n.Lang, titleKey, bodyKey string) {
	title := html.EscapeString(i18n.T(lang, titleKey))
	body := html.EscapeString(i18n.T(lang, bodyKey))
	w.WriteHeader(status)
	_, _ = w.Write([]byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>" + title + "</title></head><body><h1>" + title + "</h1><p>" + body + "</p></body></html>"))
}
