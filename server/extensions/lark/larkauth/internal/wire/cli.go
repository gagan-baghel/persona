package wire

import "time"

// CLIStatus covers the identity and token values returned by supported CLI versions.
type CLIStatus string

const (
	CLIReady         CLIStatus = "ready"
	CLIOK            CLIStatus = "ok"
	CLIAuthenticated CLIStatus = "authenticated"
	CLIValid         CLIStatus = "valid"
	CLINeedsRefresh  CLIStatus = "needs_refresh"
	CLIRefreshNeeded CLIStatus = "refresh_needed"
	CLINotSignedIn   CLIStatus = "not_signed_in"
	CLISignedOut     CLIStatus = "signed_out"
	CLIExpired       CLIStatus = "expired"
	CLIInvalid       CLIStatus = "invalid"
	CLIRevoked       CLIStatus = "revoked"
	CLIUnknown       CLIStatus = "unknown"
)

func (s CLIStatus) Valid() bool {
	switch s {
	case CLIReady, CLIOK, CLIAuthenticated, CLIValid, CLINeedsRefresh, CLIRefreshNeeded,
		CLINotSignedIn, CLISignedOut, CLIExpired, CLIInvalid, CLIRevoked:
		return true
	}
	return false
}

// CLIIdentity contains only non-secret account information.
type CLIIdentity struct {
	AppID                        AppID
	OpenID                       OpenID
	Brand, UserName              string
	LoggedIn, Expired            bool
	TokenStatus                  CLIStatus
	ExpiresAt, RefreshExpiresAt  time.Time
	GrantedScopes, MissingScopes []string
}
