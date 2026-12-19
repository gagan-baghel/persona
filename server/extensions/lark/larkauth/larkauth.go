// Package larkauth implements Feishu and Lark user OAuth and CLI identity decoding.
// The caller owns the sealed grant and serializes refreshes per binding. Codes
// and rotating grants are single-use, so only identity reads may be retried.
//
//persona:layer application
package larkauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/larkauth/internal/wire"
)

// Paths of the user OAuth. The authorization page is on the accounts site; the token and user-info endpoints are on
// the open platform.
const (
	authorizePath = "/open-apis/authen/v1/authorize"
	tokenPath     = "/open-apis/authen/v2/oauth/token"
	userInfoPath  = "/open-apis/authen/v1/user_info"
	// devicePath is the device authorization endpoint of the accounts site. It is not in the platform's public docs:
	// the path follows RFC 8628 on the same site as the app registration (/oauth/v1/app/registration), unverified.
	devicePath = "/oauth/v1/device_authorization"
)

type (
	App             = wire.App
	AppID           = wire.AppID
	Grant           = wire.Grant
	Credentials     = wire.Credentials
	Token           = wire.Token
	DeviceChallenge = wire.DeviceChallenge
	DevicePoll      = wire.DevicePoll
	Configuration   = wire.Configuration
	ConfigureIssue  = wire.ConfigureIssue
	RedirectReport  = wire.RedirectReport
	Error           = wire.Error
	CLIIdentity     = wire.CLIIdentity
)

// Client uses the host's HTTP client, clock and optional grant provider.
// It has no token cache, lock or background work.
type Client struct {
	http      *http.Client
	now       func() time.Time
	app       App
	userToken func(context.Context, Grant) (Credentials, error)
}

func NewClient(h *http.Client, now func() time.Time, app App, userToken func(context.Context, Grant) (Credentials, error)) *Client {
	return &Client{http: h, now: now, app: app, userToken: userToken}
}

// AuthorizeURL builds the authorization page with an optional PKCE verifier.
// state is the caller's opaque correlation nonce.
func AuthorizeURL(accounts, appID, redirectURI, state, verifier string, scopes []string) string {
	q := url.Values{}
	q.Set("client_id", appID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	if scope := joinScopes(scopes); scope != "" {
		q.Set("scope", scope)
	}
	if state != "" {
		q.Set("state", state)
	}
	if verifier != "" {
		q.Set("code_challenge", Challenge(verifier))
		q.Set("code_challenge_method", "S256")
	}
	return accounts + authorizePath + "?" + q.Encode()
}

// Challenge is the PKCE S256 code challenge of verifier: its SHA-256 in base64url without padding (RFC 7636).
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// joinScopes is scopes space-separated, blanks and repeats left out.
func joinScopes(scopes []string) string {
	return strings.Join(uniqueScopes(scopes), " ")
}
