package extmgr

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	loopbackAuthDefaultTTL  = 3 * time.Minute
	loopbackAuthMinTTL      = 30 * time.Second
	loopbackAuthMaxTTL      = 5 * time.Minute
	loopbackAuthDoneRetain  = time.Minute
	loopbackAuthMaxSessions = 64
	loopbackAuthTokenBytes  = 32
)

type loopbackAuthSession struct {
	token            string
	extension        string
	step             string
	expectedState    wire.AuthPromptState
	actor            string
	expiresAt        time.Time
	completedAt      time.Time
	callbackConsumed bool
	outcome          extwire.LoopbackAuthOutcome
	prompt           *authPrompt
	account          string
	detail           string
}

type loopbackAuthStore struct {
	mu      sync.Mutex
	byToken map[string]*loopbackAuthSession
	now     func() time.Time // tests may override
}

func (s *loopbackAuthStore) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *loopbackAuthStore) pruneLocked(now time.Time) {
	for tok, sess := range s.byToken {
		if sess.callbackConsumed {
			if !sess.completedAt.IsZero() && !now.Before(sess.completedAt.Add(loopbackAuthDoneRetain)) {
				delete(s.byToken, tok)
			}
			continue
		}
		if !now.Before(sess.expiresAt) {
			delete(s.byToken, tok)
		}
	}
}

func (s *loopbackAuthStore) put(tok, extID, step string, expectedState wire.AuthPromptState, actorName string, ttl time.Duration) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.currentTime()
	s.pruneLocked(now)
	if len(s.byToken) >= loopbackAuthMaxSessions {
		return "", false
	}
	if s.byToken == nil {
		s.byToken = map[string]*loopbackAuthSession{}
	}
	s.byToken[tok] = &loopbackAuthSession{
		token:         tok,
		extension:     extID,
		step:          step,
		expectedState: expectedState,
		actor:         actorName,
		expiresAt:     now.Add(ttl),
		outcome:       extwire.LoopbackOutcomePending,
	}
	return tok, true
}

func (s *loopbackAuthStore) claimCallback(tok string, gotState wire.AuthPromptState) (extID, step, actorName string, outcome extwire.LoopbackAuthOutcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.currentTime()
	s.pruneLocked(now)
	sess := s.byToken[tok]
	if sess == nil || sess.callbackConsumed || !now.Before(sess.expiresAt) {
		return "", "", "", extwire.LoopbackOutcomeInvalidOrExpired
	}
	if gotState == "" || subtle.ConstantTimeCompare([]byte(gotState), []byte(sess.expectedState)) != 1 {
		return "", "", "", extwire.LoopbackOutcomeStateMismatch
	}
	sess.callbackConsumed = true
	return sess.extension, sess.step, sess.actor, extwire.LoopbackOutcomePending
}

func (s *loopbackAuthStore) finishCallback(tok string, outcome extwire.LoopbackAuthOutcome, pr *authPrompt, account, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.byToken[tok]
	if sess == nil {
		return
	}
	sess.outcome = outcome
	sess.prompt = pr
	sess.account = account
	sess.detail = detail
	sess.completedAt = s.currentTime()
}

type loopbackAuthPollResponse struct {
	Outcome extwire.LoopbackAuthOutcome `json:"outcome"`
	Prompt  *authPrompt                 `json:"prompt,omitempty"`
	Account string                      `json:"account,omitempty"`
	Detail  string                      `json:"detail,omitempty"`
}

func (s *loopbackAuthStore) poll(extID, tok string) loopbackAuthPollResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.currentTime()
	s.pruneLocked(now)
	sess := s.byToken[tok]
	if sess == nil || sess.extension != extID {
		return loopbackAuthPollResponse{Outcome: extwire.LoopbackOutcomeInvalidOrExpired}
	}
	if !sess.callbackConsumed {
		if !now.Before(sess.expiresAt) {
			delete(s.byToken, tok)
			return loopbackAuthPollResponse{Outcome: extwire.LoopbackOutcomeInvalidOrExpired}
		}
		return loopbackAuthPollResponse{Outcome: extwire.LoopbackOutcomePending}
	}
	if sess.outcome == extwire.LoopbackOutcomePending {
		// Callback has been claimed and auth.step is currently in flight.
		return loopbackAuthPollResponse{Outcome: extwire.LoopbackOutcomePending}
	}
	resp := loopbackAuthPollResponse{
		Outcome: sess.outcome,
		Prompt:  sess.prompt,
		Account: sess.account,
		Detail:  sess.detail,
	}
	delete(s.byToken, tok)
	return resp
}

func (s *loopbackAuthStore) cancel(extID, tok string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess := s.byToken[tok]; sess != nil && sess.extension == extID {
		delete(s.byToken, tok)
	}
}

func (s *loopbackAuthStore) dropExtension(extID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tok, sess := range s.byToken {
		if sess.extension == extID {
			delete(s.byToken, tok)
		}
	}
}

func newLoopbackToken() (string, error) {
	var raw [loopbackAuthTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func loopbackTTLForPrompt(expiresAt time.Time, now time.Time) time.Duration {
	if expiresAt.IsZero() {
		return loopbackAuthDefaultTTL
	}
	d := expiresAt.Sub(now)
	if d < loopbackAuthMinTTL {
		return loopbackAuthMinTTL
	}
	if d > loopbackAuthMaxTTL {
		return loopbackAuthMaxTTL
	}
	return d
}

type loopbackAuthStartResponse struct {
	SessionToken string     `json:"session_token,omitempty"`
	CallbackURL  string     `json:"callback_url,omitempty"`
	Prompt       authPrompt `json:"prompt"`
}

func (h *Manager) loopbackAuthRoutes(
	api *http.ServeMux,
	full func(f func(w http.ResponseWriter, r *http.Request, p *extension.Extension)) http.HandlerFunc,
	running func(w http.ResponseWriter, r *http.Request, p *extension.Extension) *host.Proc,
) {
	ps := func() *extensions { return h.extensions }
	api.HandleFunc("POST /api/v1/extensions/{id}/-/auth/loopback", full(func(w http.ResponseWriter, r *http.Request, p *extension.Extension) {
		proc := running(w, r, p)
		if proc == nil {
			return
		}
		cur := ps().reg.Snapshot(p.Record.ID)
		if cur == nil || cur.Full == nil || cur.Full.Auth == nil {
			writeExtensionResponseError(w, r, http.StatusNotFound, "no_auth", i18n.Err("hub-extension_auth.no_auth"))
			return
		}
		if !cur.Full.Auth.SupportsFlow(wire.AuthModeLoopbackOauth) {
			writeExtensionResponseError(w, r, http.StatusConflict, "loopback_unsupported", i18n.Err("hub-extension_auth.loopback_unsupported"))
			return
		}
		origin := strings.TrimSpace(r.Header.Get(extwire.HeaderLoopbackOrigin))
		if origin == "" {
			writeExtensionResponseError(w, r, http.StatusForbidden, "loopback_only", i18n.Err("hub-extension_auth.loopback_only"))
			return
		}
		tok, err := newLoopbackToken()
		if err != nil {
			writeExtensionResponseErr(w, r, http.StatusInternalServerError, err)
			return
		}
		callbackURL := origin + extwire.LoopbackCallbackPrefix + tok
		if err := extwire.ValidateLoopbackCallbackURL(callbackURL); err != nil {
			writeExtensionResponseError(w, r, http.StatusForbidden, "loopback_only", i18n.Err("hub-extension_auth.loopback_only"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), authStepWait)
		defer cancel()
		wp, err := buswire.Call(ctx, proc, extwire.AuthStepMethod, wire.AuthStepParams{
			Step:        "",
			Values:      map[string]string{},
			CallbackURL: callbackURL,
		})
		if err != nil {
			writeExtensionResponseErr(w, r, http.StatusBadGateway, err)
			return
		}
		pr := authPromptFromWire(wp)
		if err := authQR(&pr.Prompt); err != nil {
			writeExtensionResponseErr(w, r, http.StatusBadGateway, err)
			return
		}
		ps().reg.Audit(r.Context(), cur.Record.ID, "auth_start", actor(r), nil)
		if pr.Done {
			ps().reg.Audit(r.Context(), cur.Record.ID, "auth_signed_in", actor(r), nil)
			_, _ = ps().askAuth(context.WithoutCancel(r.Context()), cur.Record.ID)
			writeExtensionJSON(w, r, loopbackAuthStartResponse{Prompt: pr})
			return
		}
		if wp.Kind != wire.AuthPromptKindLoopbackOauth {
			_, _ = ps().askAuth(context.WithoutCancel(r.Context()), cur.Record.ID)
			writeExtensionJSON(w, r, loopbackAuthStartResponse{Prompt: pr})
			return
		}
		if strings.TrimSpace(string(wp.State)) == "" || !extwire.IsSafeAuthWebURL(wp.URL) {
			writeExtensionResponseError(w, r, http.StatusBadGateway, "invalid_prompt", i18n.Err("hub-extension_auth.loopback_invalid_prompt"))
			return
		}
		ttl := loopbackTTLForPrompt(wp.ExpiresAt, ps().loopback.currentTime())
		if _, ok := ps().loopback.put(tok, cur.Record.ID, wp.Step, wp.State, actor(r), ttl); !ok {
			writeExtensionResponseError(w, r, http.StatusTooManyRequests, "loopback_busy", i18n.Err("hub-extension_auth.loopback_busy"))
			return
		}
		_, _ = ps().askAuth(context.WithoutCancel(r.Context()), cur.Record.ID)
		writeExtensionJSON(w, r, loopbackAuthStartResponse{
			SessionToken: tok,
			CallbackURL:  callbackURL,
			Prompt:       pr,
		})
	}))
	api.HandleFunc("GET /api/v1/extensions/{id}/-/auth/loopback/{token}", full(func(w http.ResponseWriter, r *http.Request, p *extension.Extension) {
		tok := r.PathValue("token")
		if !extwire.ValidLoopbackToken(tok) {
			writeExtensionJSON(w, r, loopbackAuthPollResponse{Outcome: extwire.LoopbackOutcomeInvalidOrExpired})
			return
		}
		writeExtensionJSON(w, r, ps().loopback.poll(p.Record.ID, tok))
	}))
	api.HandleFunc("DELETE /api/v1/extensions/{id}/-/auth/loopback/{token}", full(func(w http.ResponseWriter, r *http.Request, p *extension.Extension) {
		if tok := r.PathValue("token"); extwire.ValidLoopbackToken(tok) {
			ps().loopback.cancel(p.Record.ID, tok)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// completeLoopbackAuthCallback validates a one-time loopback OAuth callback forwarded by the hub,
// submits code+state to the extension's auth.step, and broadcasts extension_auth on sign-in.
func (h *Manager) completeLoopbackAuthCallback(ctx context.Context, p extwire.LoopbackAuthCallbackParams) (extwire.LoopbackAuthCallbackResult, error) {
	if result, found := h.completeConnectorOAuth(ctx, p); found {
		return result, nil
	}
	ps := h.extensions
	if ps == nil || !extwire.ValidLoopbackToken(p.Token) {
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeInvalidOrExpired}, nil
	}
	extID, step, actorName, claimOutcome := ps.loopback.claimCallback(p.Token, p.State)
	if claimOutcome != extwire.LoopbackOutcomePending {
		return extwire.LoopbackAuthCallbackResult{Outcome: claimOutcome}, nil
	}
	if strings.TrimSpace(p.ErrorReason) != "" {
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeOAuthError, nil, "", "")
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeOAuthError}, nil
	}
	if strings.TrimSpace(p.Code) == "" {
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeFailed, nil, "", "")
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeFailed}, nil
	}
	cur := ps.reg.Snapshot(extID)
	proc := ps.authProc(cur)
	if cur == nil || cur.Full == nil || cur.Full.Auth == nil || proc == nil {
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeFailed, nil, "", "")
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeFailed}, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, authStepWait)
	defer cancel()
	wp, err := buswire.Call(callCtx, proc, extwire.AuthStepMethod, wire.AuthStepParams{
		Step:   step,
		Values: map[string]string{"code": p.Code, "state": string(p.State)},
	})
	if err != nil {
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeFailed, nil, "", err.Error())
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeFailed}, nil
	}
	pr := authPromptFromWire(wp)
	if err := authQR(&pr.Prompt); err != nil {
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeFailed, nil, "", err.Error())
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeFailed}, nil
	}
	if pr.Done {
		ps.reg.Audit(context.WithoutCancel(ctx), cur.Record.ID, "auth_signed_in", actorName, nil)
		_, _ = ps.askAuth(context.WithoutCancel(ctx), cur.Record.ID)
		ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeCompleted, &pr, pr.Account, "")
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeCompleted}, nil
	}
	ps.loopback.finishCallback(p.Token, extwire.LoopbackOutcomeNextStep, &pr, pr.Account, pr.Error)
	return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeNextStep}, nil
}
