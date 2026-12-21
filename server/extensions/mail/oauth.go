package mail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/mail/internal/wire"
)

type (
	OAuthStart         = wire.OAuthStart
	OAuthFinishRequest = wire.OAuthFinishRequest
	GoogleConfig       = wire.GoogleConfig
	MicrosoftConfig    = wire.MicrosoftConfig
	OAuthNonce         = wire.OAuthNonce
)

// OAuth belongs to one service. Its replay window and settings never cross hosts.
type OAuth struct {
	box                           Box
	now                           func() time.Time
	endpoint                      func(microsoft bool) (*http.Client, string)
	mu                            sync.Mutex
	usedStates                    map[OAuthNonce]time.Time
	googleClientID                string
	msDefaultClientID, msRedirect string
	msClientID                    string
	msClientLoaded                bool
	msClientMu                    chan struct{}
}

func NewOAuth(box Box, now func() time.Time, endpoint func(bool) (*http.Client, string)) *OAuth {
	return &OAuth{box: box, now: now, endpoint: endpoint, usedStates: make(map[OAuthNonce]time.Time), msClientMu: make(chan struct{}, 1)}
}

func (s *OAuth) SetGoogleClientID(id string) { s.googleClientID = strings.TrimSpace(id) }

// Gmail "Sign in with Google": the app opens Google's consent page in the system browser
// (ASWebAuthenticationSession), Google redirects to the reversed client ID scheme of an
// iOS OAuth client, and the hub exchanges the code (PKCE, no client secret) for a refresh
// token. IMAP and SMTP then authenticate with SASL XOAUTH2. See docs/extensions/mail.md.

const (
	AuthOAuth2 = "oauth2"

	googleScopes    = "https://mail.google.com/ openid email"
	oauthPendingTTL = 15 * time.Minute
)

const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleTokenURL = "https://oauth2.googleapis.com/token"
)

// oauthState is what the state parameter carries, sealed with the store key: the flow survives a
// hub restart (or a redeploy) while the user is on Google's pages.
type oauthState struct {
	Verifier string        `json:"v"`
	Created  int64         `json:"t"`
	ClientID OAuthClientID `json:"c,omitempty"` // Microsoft: the client the flow started with (the user may change it meanwhile)
}

func (s *OAuth) sealState(st oauthState) (OAuthNonce, error) {
	plain, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	enc, err := seal(s.box, string(plain))
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	return OAuthNonce(base64.RawURLEncoding.EncodeToString(raw)), nil
}

func (s *OAuth) openState(state OAuthNonce) (*oauthState, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(string(state))
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(string(state), "\r\n") {
		return nil, errors.New("invalid state")
	}
	plain, err := s.box.Open(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		return nil, err
	}
	var st oauthState
	if err := json.Unmarshal([]byte(plain), &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// googleRedirectURI is the redirect of an iOS OAuth client: its reversed client ID as the scheme.
func googleRedirectURI(clientID string) (scheme, uri string) {
	parts := strings.Split(clientID, ".")
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	scheme = strings.Join(parts, ".")
	return scheme, scheme + ":/oauth2redirect"
}

func randomURLSafe(n int) string {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *OAuth) GoogleConfig() GoogleConfig {
	return GoogleConfig{Configured: s.googleClientID != ""}
}

var ErrGoogleNotConfigured = errors.New("Google sign-in is not configured")

// StartGoogleOAuth begins a "Sign in with Google" flow. loginHint preselects an account.
func (s *OAuth) StartGoogleOAuth(loginHint string) (*OAuthStart, error) {
	if s.googleClientID == "" {
		return nil, ErrGoogleNotConfigured
	}
	verifier := randomURLSafe(48)
	state, err := s.sealState(oauthState{Verifier: verifier, Created: s.now().Unix()})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(verifier))
	scheme, redirect := googleRedirectURI(s.googleClientID)
	q := url.Values{
		"client_id":             {s.googleClientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {googleScopes},
		"state":                 {string(state)},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		// offline + consent: always hand out a refresh token, also when re-authorizing.
		"access_type": {"offline"},
		"prompt":      {"select_account consent"},
	}
	if hint := normalizeEmail(loginHint); hint != "" {
		q.Set("login_hint", hint)
	}

	return &OAuthStart{AuthURL: googleAuthURL + "?" + q.Encode(), CallbackScheme: scheme, Nonce: state}, nil
}

// FinishGoogleOAuth exchanges the authorization code, verifies IMAP and SMTP access and saves
// the account. Signing in again with an existing Gmail account replaces its credentials.
func (s *OAuth) FinishGoogleOAuth(ctx context.Context, req OAuthFinishRequest, verify Verify, commit CommitSignIn) (*MailAccount, error) {
	// Each state is good for one attempt (remembered in memory; Google's codes are single use anyway).
	st, err := s.claimState(req.Nonce, false)
	if err != nil {
		return nil, err
	}
	if req.Failure == "access_denied" {
		return nil, errors.New("Google sign-in failed: access_denied")
	}
	if req.Failure != "" {
		return nil, errors.New("Google sign-in failed")
	}
	if req.Code == "" {
		return nil, errors.New("code is required")
	}

	_, redirect := googleRedirectURI(s.googleClientID)
	tr, err := s.exchange(ctx, false, url.Values{
		"client_id":     {s.googleClientID},
		"code":          {req.Code},
		"code_verifier": {st.Verifier},
		"redirect_uri":  {redirect},
		"grant_type":    {"authorization_code"},
	})
	if err != nil {
		return nil, err
	}
	if tr.RefreshToken == "" {
		return nil, errors.New("Google returned no refresh token, sign in again")
	}
	if !strings.Contains(" "+tr.Scope+" ", " https://mail.google.com/ ") {
		return nil, errors.New("Gmail access was not granted: tick the mail permission on Google's consent page")
	}
	email, err := idTokenEmail(tr.IDToken)
	if err != nil {
		return nil, err
	}

	a, err := BuildAccount(AddAccountRequest{Email: email, Provider: ProviderGmail, Auth: AuthOAuth2})
	if err != nil {
		return nil, err
	}
	a.OAuth = &OAuthCreds{ClientID: OAuthClientID(s.googleClientID), RefreshToken: tr.RefreshToken}

	return s.verifySignIn(ctx, a, tr, verify, commit)
}

// A candidate's access token is only available to its own verification. It joins
// the account cache atomically with a successful durable commit.
type CommitSignIn func(*MailAccount, *Grant) (*MailAccount, error)
type verification struct {
	account *MailAccount
	token   string
}
type verificationKey struct{}

func VerificationToken(ctx context.Context, a *MailAccount) (string, bool) {
	v, ok := ctx.Value(verificationKey{}).(verification)
	if !ok || v.account != a || ctx.Err() != nil {
		return "", false
	}
	return v.token, true
}

func (s *OAuth) verifySignIn(ctx context.Context, a *MailAccount, tr *tokenResponse, verify Verify, commit CommitSignIn) (*MailAccount, error) {
	g := NewGrant(a)
	g.store(tr, s.now())
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = context.WithValue(ctx, verificationKey{}, verification{a, tr.AccessToken})
	if err := verify(ctx, a); err != nil {
		if a.Provider == ProviderOutlook {
			return nil, OutlookHint(err)
		}
		return nil, err
	}
	return commit(a, g)
}

// tokenResponse is the subset of Google's token endpoint reply we use.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	IDToken      string `json:"id_token"`
	Failure      string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// Do not forward a bearer or replay a token form on a redirect.
func sendDirect(client *http.Client, req *http.Request) (*http.Response, error) {
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return direct.Do(req)
}

// Never return the response body or provider descriptions. Token endpoints
// can include the request's credentials even in error messages.
func (s *OAuth) exchange(ctx context.Context, ms bool, form url.Values) (*tokenResponse, error) {
	client, endpoint := s.endpoint(ms)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := sendDirect(client, req)
	if err != nil {
		return nil, fmt.Errorf("oauth: token request: %w", err)
	}
	defer resp.Body.Close()
	var tr tokenResponse
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("oauth: read token response: %w", err)
	}
	if json.Unmarshal(body, &tr) != nil {
		return nil, fmt.Errorf("oauth: invalid token response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || tr.AccessToken == "" || tr.Failure != "" {
		refreshing := form.Get("grant_type") == "refresh_token"
		if ms {
			return nil, MicrosoftError(tr.Failure, tr.ErrorDesc, s.redirectURI(), refreshing)
		}
		if refreshing && tr.Failure == "invalid_grant" {
			return nil, ErrGoogleRevoked
		}
		return nil, fmt.Errorf("oauth: token endpoint returned HTTP %d", resp.StatusCode)
	}
	return &tr, nil
}

// idTokenEmail reads the verified email from an ID token. The token came straight from Google's
// token endpoint over TLS, so its signature does not need checking (OpenID Connect Core 3.1.3.7).
func idTokenEmail(idToken string) (string, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return "", errors.New("oauth: Google returned no ID token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("oauth: decode ID token: %w", err)
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", fmt.Errorf("oauth: parse ID token: %w", err)
	}
	if claims.Email == "" || !claims.EmailVerified {
		return "", errors.New("oauth: Google account has no verified email")
	}
	return normalizeEmail(claims.Email), nil
}

// claimState opens a sign-in's state; each is good for one attempt within oauthPendingTTL.
func (s *OAuth) claimState(state OAuthNonce, microsoft bool) (*oauthState, error) {
	st, err := s.openState(state)
	if err != nil || (st.ClientID != "") != microsoft || st.Verifier == "" || s.now().Sub(time.Unix(st.Created, 0)) > oauthPendingTTL {
		return nil, errors.New("invalid or expired sign-in, start again")
	}
	s.mu.Lock()
	now := s.now()
	for k, at := range s.usedStates {
		if now.Sub(at) > oauthPendingTTL {
			delete(s.usedStates, k)
		}
	}
	_, used := s.usedStates[state]
	s.usedStates[state] = now
	s.mu.Unlock()
	if used {
		return nil, errors.New("invalid or expired sign-in, start again")
	}
	return st, nil
}
