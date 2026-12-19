// Package wire defines the inputs and results shared by Lark OAuth and its host.
//
//persona:layer contract
package wire

import "time"

type AppID string
type OpenID string
type UnionID string

// App carries the resolved sites and the app's credentials for a single call.
type App struct {
	AppID          AppID
	AppSecret      string
	Accounts, Open string
}

type GrantType string

const (
	GrantAuthorizationCode GrantType = "authorization_code"
	GrantRefreshToken      GrantType = "refresh_token"
)

func (g GrantType) Valid() bool {
	return g == GrantAuthorizationCode || g == GrantRefreshToken
}

type Grant struct {
	GrantType                                     GrantType
	Code, RedirectURI, CodeVerifier, RefreshToken string
}

// Credentials is the common answer of the platform and a delegated token source.
type Credentials struct {
	AccessToken      string `json:"access_token"`
	ExpiresIn        int64  `json:"expires_in"`
	RefreshToken     string `json:"refresh_token"`
	RefreshExpiresIn int64  `json:"refresh_token_expires_in"`
	Scope            string `json:"scope"`
}

// Token is the issued pair and the identity read with its access token.
type Token struct {
	AccessToken, RefreshToken   string
	ExpiresAt, RefreshExpiresAt time.Time
	Scopes                      []string
	OpenID                      OpenID
	UnionID                     UnionID
	TenantKey, Name             string
}

type DeviceChallenge struct {
	DeviceCode, URL, UserCode string
	ExpiresIn, Interval       int
}

type DeviceStatus string

const (
	DevicePending  DeviceStatus = "pending"
	DeviceSlowDown DeviceStatus = "slow_down"
	DeviceDone     DeviceStatus = "done"
	DeviceExpired  DeviceStatus = "expired"
	DeviceDenied   DeviceStatus = "denied"
	DeviceFailed   DeviceStatus = "failed"
)

func (s DeviceStatus) Valid() bool {
	switch s {
	case DevicePending, DeviceSlowDown, DeviceDone, DeviceExpired, DeviceDenied, DeviceFailed:
		return true
	}
	return false
}

type DevicePoll struct {
	Status    DeviceStatus
	Token     Token
	ErrorText string
}

// ConfigureIssue identifies the outcome reported by the app configuration API.
type ConfigureIssue string

const (
	IssueNone          ConfigureIssue = ""
	IssueNoApp         ConfigureIssue = "no_app"
	IssuePatchScope    ConfigureIssue = "patch_scope"
	IssueUnderReview   ConfigureIssue = "under_review"
	IssueBotCapability ConfigureIssue = "bot_capability"
	IssueNotSelfBuilt  ConfigureIssue = "not_self_built"
	IssueIncompatible  ConfigureIssue = "incompatible"
	IssueUnreachable   ConfigureIssue = "unreachable"
)

func (i ConfigureIssue) Valid() bool {
	switch i {
	case IssueNone, IssueNoApp, IssuePatchScope, IssueUnderReview, IssueBotCapability, IssueNotSelfBuilt, IssueIncompatible, IssueUnreachable:
		return true
	}
	return false
}

// Configuration is the result of the bot client's app configuration request.
type Configuration struct {
	Configured, Published, Skipped bool
	Issue                          ConfigureIssue
}

type RedirectReport struct {
	Configured, Published, Awaiting bool
	MissingPatch                    bool
	ConsoleURL, Detail              string
}

type ErrorKind string

const (
	ErrKindAuth         ErrorKind = "auth"
	ErrKindInvalidGrant ErrorKind = "invalid_grant"
	ErrKindScope        ErrorKind = "scope"
	ErrKindRateLimited  ErrorKind = "rate_limited"
	ErrKindTransient    ErrorKind = "transient"
	ErrKindOther        ErrorKind = "other"
)

func (k ErrorKind) Valid() bool {
	switch k {
	case ErrKindAuth, ErrKindInvalidGrant, ErrKindScope, ErrKindRateLimited, ErrKindTransient, ErrKindOther:
		return true
	}
	return false
}

type Error struct {
	Kind       ErrorKind
	Op         string
	Code       int
	Msg        string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	return "lark " + e.Op + ": " + string(e.Kind) + " " + e.Msg
}
