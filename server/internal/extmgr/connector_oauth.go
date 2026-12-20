package extmgr

import (
	"context"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type connectorOAuthSession struct {
	lang                             i18n.Lang
	id, actor, state, callback, step string
	expires                          time.Time
	prompt                           connector.Prompt
	consumed, finished               bool
	outcome                          extwire.LoopbackAuthOutcome
	login                            connector.Login
	complete                         func(context.Context, map[string]string) (connector.Prompt, error)
}

type connectorOAuthStore struct {
	mu       sync.Mutex
	sessions map[string]*connectorOAuthSession
}

func (s *connectorOAuthStore) prune(now time.Time) {
	for key, p := range s.sessions {
		if !now.Before(p.expires) {
			if p.finished {
				delete(s.sessions, key)
				continue
			}
			p.consumed = true
			p.finished = true
			p.outcome = extwire.LoopbackOutcomeInvalidOrExpired
			p.prompt = connector.Prompt{Step: p.step, Error: i18n.T(p.lang, "hub-extension_auth.loopback_cb_expired_body")}
			p.expires = now.Add(time.Minute)
		}
	}
}

func (s *connectorOAuthStore) register(p *connectorOAuthSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(time.Now())
	if !p.expires.After(time.Now()) || p.expires.After(time.Now().Add(5*time.Minute)) {
		return errors.New("invalid authorization expiration")
	}
	if s.sessions == nil {
		s.sessions = map[string]*connectorOAuthSession{}
	}
	if len(s.sessions) >= 64 {
		return errors.New("too many pending authorizations")
	}
	if _, exists := s.sessions[p.state]; exists {
		return errors.New("authorization state already in use")
	}
	for key, old := range s.sessions {
		if old.id == p.id {
			delete(s.sessions, key)
		}
	}
	s.sessions[p.state] = p
	return nil
}

func (s *connectorOAuthStore) poll(id, actor, step string) (connector.Prompt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(time.Now())
	for _, p := range s.sessions {
		if p.id == id && p.actor == actor && p.step == step {
			return p.prompt, true
		}
	}
	return connector.Prompt{}, false
}

func (h *Manager) completeConnectorOAuth(ctx context.Context, p extwire.LoopbackAuthCallbackParams) (extwire.LoopbackAuthCallbackResult, bool) {
	s := &h.connectorOAuth
	s.mu.Lock()
	s.prune(time.Now())
	sess := s.sessions[p.Token]
	if sess == nil {
		s.mu.Unlock()
		return extwire.LoopbackAuthCallbackResult{}, false
	}
	if sess.consumed || subtle.ConstantTimeCompare([]byte(sess.state), []byte(p.State)) != 1 {
		s.mu.Unlock()
		return extwire.LoopbackAuthCallbackResult{Outcome: extwire.LoopbackOutcomeInvalidOrExpired}, true
	}
	sess.consumed = true
	s.mu.Unlock()
	result := connector.Prompt{Step: sess.step, Error: i18n.T(sess.lang, "hub-extension_auth.loopback_cb_failed_body")}
	outcome := extwire.LoopbackOutcomeOAuthError
	if p.ErrorReason == "" && p.Code != "" {
		callCtx, cancel := context.WithTimeout(ctx, authStepWait)
		defer cancel()
		values := map[string]string{"code": p.Code, "state": string(p.State), "callback_url": sess.callback}
		var pr connector.Prompt
		var err error
		if sess.complete != nil {
			pr, err = sess.complete(callCtx, values)
		} else {
			pr, err = h.connectorLoginStep(connectorwire.WithLoginCallbackURL(callCtx, sess.callback), sess.id, sess.login, sess.step, values)
		}
		if err == nil {
			result = pr
			if pr.Done {
				outcome = extwire.LoopbackOutcomeCompleted
			} else {
				outcome = extwire.LoopbackOutcomeNextStep
			}
		} else {
			outcome = extwire.LoopbackOutcomeFailed
		}
	}
	s.mu.Lock()
	sess.prompt = result
	sess.outcome = outcome
	sess.finished = true
	s.mu.Unlock()
	return extwire.LoopbackAuthCallbackResult{Outcome: outcome}, true
}

func (s *connectorOAuthStore) cancel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, p := range s.sessions {
		if p.id == id {
			delete(s.sessions, key)
		}
	}
}
