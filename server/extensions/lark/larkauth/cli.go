package larkauth

import (
	"cmp"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/larkauth/internal/wire"
)

// CLIBrand selects the CLI cloud for the bot app's domain.
func CLIBrand(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "lark" || d == "larksuite" || strings.Contains(d, "larksuite.com") {
		return "lark"
	}
	return "feishu"
}

func normalized(s wire.CLIStatus) wire.CLIStatus {
	v := strings.ToLower(strings.TrimSpace(string(s)))
	value := wire.CLIStatus(strings.ReplaceAll(strings.ReplaceAll(v, "-", "_"), " ", "_"))
	if value == "" || value.Valid() {
		return value
	}
	// Older versions qualify failures, e.g. refresh_token_expired.
	for _, end := range []wire.CLIStatus{wire.CLIExpired, wire.CLIInvalid, wire.CLIRevoked} {
		if strings.Contains(v, string(end)) {
			return end
		}
	}
	return wire.CLIUnknown
}

func expiredStatus(s wire.CLIStatus) bool {
	return s == wire.CLIExpired || s == wire.CLIInvalid || s == wire.CLIRevoked
}

// cliReport decodes both nested and legacy auth status reports.
type cliReport struct {
	AppID              string   `json:"appId"`
	AppIDSnake         string   `json:"app_id"`
	Brand              string   `json:"brand"`
	MissingScopes      []string `json:"missingScopes"`
	MissingScopesSnake []string `json:"missing_scopes"`
	Identities         struct {
		User *authIdentityWire `json:"user"`
	} `json:"identities"`
	// A few early CLI builds returned the user fields at the top level. Keep the
	// fallback so recorded contracts remain useful across the pinned range.
	User authIdentityWire `json:"user"`
}

type authIdentityWire struct {
	Status              wire.CLIStatus `json:"status"`
	Available           *bool          `json:"available"`
	Message             string         `json:"message"`
	OpenID              string         `json:"openId"`
	OpenIDSnake         string         `json:"open_id"`
	UserName            string         `json:"userName"`
	UserNameSnake       string         `json:"user_name"`
	TokenStatus         wire.CLIStatus `json:"tokenStatus"`
	TokenStatusSnake    wire.CLIStatus `json:"token_status"`
	Scope               string         `json:"scope"`
	Scopes              []string       `json:"scopes"`
	MissingScopes       []string       `json:"missingScopes"`
	MissingScopesSnake  []string       `json:"missing_scopes"`
	ExpiresAt           string         `json:"expiresAt"`
	ExpiresAtSnake      string         `json:"expires_at"`
	RefreshExpiresAt    string         `json:"refreshExpiresAt"`
	RefreshExpiresSnake string         `json:"refresh_expires_at"`
}

// DecodeCLI evaluates the refresh expiry on every read, even for a cached report.
func DecodeCLI(data []byte, now time.Time) (CLIIdentity, error) {
	var w cliReport
	if err := json.Unmarshal(data, &w); err != nil {
		return CLIIdentity{}, err
	}
	// A nested user takes precedence even when unavailable or using snake_case.
	user := cmp.Or(w.Identities.User, &w.User)
	status := normalized(user.Status)
	tokenStatus := normalized(cmp.Or(user.TokenStatus, user.TokenStatusSnake))
	expires := parseTime(cmp.Or(user.ExpiresAt, user.ExpiresAtSnake))
	refreshExpires := parseTime(cmp.Or(user.RefreshExpiresAt, user.RefreshExpiresSnake))
	openID := cmp.Or(user.OpenID, user.OpenIDSnake)
	name := cmp.Or(user.UserName, user.UserNameSnake)
	missing := append(append([]string(nil), w.MissingScopes...), w.MissingScopesSnake...)
	missing = append(missing, user.MissingScopes...)
	missing = append(missing, user.MissingScopesSnake...)
	granted := user.Scopes
	if len(granted) == 0 {
		granted = strings.Fields(user.Scope)
	}
	// expiresAt belongs to the short-lived access token. lark-cli refreshes it
	// automatically on the next user API call while refreshExpiresAt remains in
	// the future, so it must not make the connector look signed out.
	expired := expiredStatus(tokenStatus) || expiredStatus(status) ||
		(!refreshExpires.IsZero() && !refreshExpires.After(now))
	available := user.Available == nil || *user.Available
	return CLIIdentity{
		AppID: wire.AppID(cmp.Or(w.AppID, w.AppIDSnake)), Brand: w.Brand, UserName: name, OpenID: wire.OpenID(openID),
		LoggedIn: available && !expired && ready(status, tokenStatus, user.Message), Expired: expired,
		TokenStatus: tokenStatus, ExpiresAt: expires, RefreshExpiresAt: refreshExpires,
		GrantedScopes: uniqueScopes(granted), MissingScopes: uniqueScopes(missing),
	}, nil
}

func ready(s, token wire.CLIStatus, message string) bool {
	switch token {
	case wire.CLISignedOut, wire.CLINotSignedIn, wire.CLIUnknown:
		return false
	}
	switch s {
	case wire.CLIReady, wire.CLIOK, wire.CLIAuthenticated, wire.CLINeedsRefresh, wire.CLIRefreshNeeded:
		return true
	case "":
		return token == wire.CLIValid || token == wire.CLIReady || strings.Contains(strings.ToLower(message), "refresh")
	}
	return false
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func uniqueScopes(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
