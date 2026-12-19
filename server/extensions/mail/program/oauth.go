package program

import (
	"context"
	"errors"
	"net/http"

	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

type (
	GoogleConfig       = portable.GoogleConfig
	OAuthStart         = portable.OAuthStart
	OAuthFinishRequest = portable.OAuthFinishRequest
	OAuthNonce         = portable.OAuthNonce
)

const AuthOAuth2 = portable.AuthOAuth2

var (
	httpClient     = &http.Client{Timeout: networkTimeout}
	googleTokenURL = portable.GoogleTokenURL
)

// errGoogleNotConfigured says who sets Google sign-in up and what works meanwhile, in the client's language (English
// without one). Every language's text keeps "not configured": Android apps that do not read google/config match that
// phrase to fall back to the app-password form.
var errGoogleNotConfigured = i18n.ErrEnglish("mail-oauth.google_not_configured")

// googleNotConfiguredText is errGoogleNotConfigured in r's language: the signed-in user's, else Accept-Language.
func googleNotConfiguredText(r *http.Request) string {
	l := i18n.From(r.Context())
	if l == "" {
		l = i18n.FromRequest(r)
	}
	return i18n.Localize(errGoogleNotConfigured, l)
}

func (s *Service) GoogleConfig() GoogleConfig { return s.oauth.GoogleConfig() }

func (s *Service) StartGoogleOAuth(hint string) (*OAuthStart, error) {
	st, err := s.oauth.StartGoogleOAuth(hint)
	if errors.Is(err, portable.ErrGoogleNotConfigured) {
		return nil, errGoogleNotConfigured
	}
	return st, err
}

func (s *Service) FinishGoogleOAuth(ctx context.Context, req OAuthFinishRequest) (*MailAccount, error) {
	return s.oauth.FinishGoogleOAuth(ctx, req, s.testAccount, s.signInCommit())
}

func (s *Service) currentLocked(a *MailAccount) bool {
	select {
	case <-s.stop:
		return false
	default:
	}
	id := a.ID.String()
	return portable.Matches(a, s.accts[id], s.access[id])
}

func (s *Service) grant(a *MailAccount) (*portable.Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.currentLocked(a) {
		return nil, portable.ErrRetired
	}
	id := a.ID.String()
	g := s.access[id]
	if g == nil {
		g = portable.NewGrant(s.accts[id])
		s.access[id] = g
	}
	return g, g.Check()
}

// No fallback to the caller's credentials when the account has disappeared.
func (s *Service) oauthToken(ctx context.Context, a *MailAccount) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if token, ok := portable.VerificationToken(ctx, a); ok {
		return token, nil
	}
	if ctx.Value(candidateKey{}) == a && a.Auth != AuthOAuth2 {
		return "", nil
	}
	g, err := s.grant(a)
	if err != nil || a.Auth != AuthOAuth2 {
		return "", err
	}
	id := a.ID.String()
	token, err := g.Access(ctx, s.oauth, func(next string) error { return s.rotateRefresh(id, g, next) })
	s.mu.Lock()
	if s.access[id] != g || !s.currentLocked(a) {
		s.mu.Unlock()
		return "", portable.ErrRetired
	}
	if err != nil && loginRefused(err) {
		s.noteLoginLocked(id, err)
		c := s.conns[id]
		delete(s.conns, id)
		s.mu.Unlock()
		if c != nil {
			c.c.Close()
		}
		return "", err
	}
	s.mu.Unlock()
	return token, err
}

func (s *Service) rotateRefresh(id string, g *portable.Grant, next string) error {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	s.mu.Lock()
	if s.access[id] != g || s.accts[id] == nil {
		s.mu.Unlock()
		return portable.ErrRetired
	}
	updated := cloneAccount(s.accts[id])
	s.mu.Unlock()

	updated.OAuth.RefreshToken = next
	return s.commitAccount(id, updated, false, func() { g.Rotated(next) })
}

// gmailAPIBase is the Gmail API. OAuth Gmail accounts send through it rather than SMTP: some hub machines cannot
// reach smtp.gmail.com on 465 or 587, while HTTPS to Google works, and https://mail.google.com/ covers both.
var gmailAPIBase = "https://gmail.googleapis.com"

func (s *Service) gmailAPICheck(ctx context.Context, a *MailAccount) error {
	token, err := s.oauthToken(ctx, a)
	if err != nil {
		return err
	}
	err = portable.GmailCheck(ctx, s.googleHTTP, gmailAPIBase, token, a.Email)
	return s.gmailResult(a, err)
}

// gmailAPISend sends a rendered message. Gmail delivers to the Bcc header and strips it, and files the message
// in Sent itself.
func (s *Service) gmailAPISend(ctx context.Context, a *MailAccount, bcc []Address, raw []byte) error {
	body, err := portable.GmailSendBody(bcc, raw)
	if err != nil {
		return err
	}
	token, err := s.oauthToken(ctx, a)
	if err != nil {
		return err
	}
	err = portable.GmailAPI(ctx, s.googleHTTP, gmailAPIBase, token, http.MethodPost, "/gmail/v1/users/me/messages/send", body, nil)
	return s.gmailResult(a, err)
}

// A refused bearer must not serve another operation. The next request may
// still obtain a new one if the provider accepts the refresh token.
func (s *Service) gmailResult(a *MailAccount, err error) error {
	if errors.Is(err, portable.ErrGmailUnauthorized) {
		s.recordLogin(a, err)
	}
	return err
}
