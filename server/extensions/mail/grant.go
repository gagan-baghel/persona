package mail

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"sync/atomic"
	"time"
)

var ErrRetired = errors.New("mail: sign-in is no longer active")

// Grant serializes refresh for one committed login, never for a token string.
// Retirement must not wait for an in-flight HTTP exchange.
type Grant struct {
	gate     chan struct{}
	disabled atomic.Pointer[error]
	token    string
	expires  time.Time
	creds    OAuthCreds
	// Protected by the host's account lock, together with the committed row.
	previous [32]byte
}

func NewGrant(a *MailAccount) *Grant {
	g := &Grant{gate: make(chan struct{}, 1)}
	if a.OAuth != nil {
		g.creds = *a.OAuth
	}
	return g
}

func (g *Grant) Retire() { g.disable(ErrRetired) }

func (g *Grant) disable(reason error) { g.disabled.Store(&reason) }

// Check also guards clients that prepared a login before a revocation.
func (g *Grant) Check() error {
	if reason := g.disabled.Load(); reason != nil {
		return *reason
	}
	return nil
}

// Rotated allows a queued operation from immediately before a refresh to use
// its successor. Reauthorization replaces the entire grant instead.
func (g *Grant) Rotated(next string) {
	g.previous = sha256.Sum256([]byte(g.creds.RefreshToken))
	g.creds.RefreshToken = next
}

// Matches binds a detached snapshot to the same account, destination and login.
func Matches(a, current *MailAccount, g *Grant) bool {
	if current == nil {
		return false
	}
	x, y := *a, *current
	x.OAuth, y.OAuth = nil, nil
	if x != y {
		return false
	}
	if a.Auth != AuthOAuth2 {
		return true
	}
	c, d := a.OAuth, current.OAuth
	if c == nil || d == nil {
		return c == d
	}
	if (a.Provider == ProviderOutlook) != (c.Provider == oauthMicrosoft) {
		return false
	}
	if c.RefreshToken == "" || c.ClientID != d.ClientID || c.Provider != d.Provider {
		return false
	}
	return c.RefreshToken == d.RefreshToken || g != nil && g.previous == sha256.Sum256([]byte(c.RefreshToken))
}

func (g *Grant) store(tr *tokenResponse, now time.Time) {
	seconds := tr.ExpiresIn
	if seconds <= 0 {
		seconds = 3600
	}
	g.token, g.expires = tr.AccessToken, now.Add(time.Duration(seconds)*time.Second)
}

// Access uses the grant’s latest credentials after waiting. The caller commits a
// rotated refresh token before the corresponding access token is published.
func (g *Grant) Access(ctx context.Context, s *OAuth, rotate func(string) error) (string, error) {
	select {
	case g.gate <- struct{}{}:
		defer func() { <-g.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := g.Check(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if g.token != "" && s.now().Add(time.Minute).Before(g.expires) {
		return g.token, nil
	}
	creds := g.creds
	if creds.RefreshToken == "" {
		return "", errors.New("mail: missing OAuth credentials")
	}
	if creds.Provider != "" && creds.Provider != oauthMicrosoft {
		return "", errors.New("mail: unknown OAuth provider")
	}
	// No scope parameter on refresh: reuse the original consent, including
	// narrower historical grants. Only an interactive sign-in requests scopes.
	tr, err := s.exchange(ctx, creds.Provider == oauthMicrosoft, url.Values{
		"client_id":     {creds.ClientID.String()},
		"refresh_token": {creds.RefreshToken},
		"grant_type":    {"refresh_token"},
	})
	if err := g.Check(); err != nil {
		return "", err
	}
	if err != nil {
		if LoginRefused(err) {
			g.token = ""
			g.disable(err)
		}
		return "", err
	}
	if tr.RefreshToken != "" && tr.RefreshToken != creds.RefreshToken {
		if err := rotate(tr.RefreshToken); err != nil {
			return "", err
		}
	}
	g.store(tr, s.now())
	return g.token, nil
}
