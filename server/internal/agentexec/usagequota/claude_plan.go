// Claude plan/tier normalization and the non-secret .claude.json oauthAccount parsing. The file
// read and its stat-based cache stay in the node root.

package usagequota

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

// ClaudePlanMaxBytes caps a normalized plan text.
const ClaudePlanMaxBytes = 64

// localPlan is the non-secret subscription tier and hashed account key read from .claude.json.
type localPlan struct {
	Plan            string
	FromDisplayName bool
	AccountKey      string
}

// ClaudeGlobalConfigPath returns the global .claude.json path for configDir ("" is ~/.claude.json).
func ClaudeGlobalConfigPath(home, configDir string) string {
	if configDir != "" {
		return filepath.Join(configDir, ".claude.json")
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude.json")
}

// ParseClaudeLocalPlan extracts tier and hashed account key from .claude.json bytes.
func ParseClaudeLocalPlan(data []byte) localPlan {
	var cfg struct {
		OAuthAccount *struct {
			AccountUUID               string `json:"accountUuid"`
			OrganizationUUID          string `json:"organizationUuid"`
			PlanDisplayName           string `json:"planDisplayName"`
			UserRateLimitTier         string `json:"userRateLimitTier"`
			OrganizationRateLimitTier string `json:"organizationRateLimitTier"`
			OrganizationType          string `json:"organizationType"`
			SeatTier                  string `json:"seatTier"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &cfg) != nil || cfg.OAuthAccount == nil {
		return localPlan{}
	}
	a := cfg.OAuthAccount
	accountKey := ClaudeLocalAccountKey(a.AccountUUID, a.OrganizationUUID)
	inferred := ""
	for _, raw := range []string{a.UserRateLimitTier, a.OrganizationRateLimitTier, a.OrganizationType, a.SeatTier} {
		if p := NormalizeClaudeTier(raw); p != "" {
			inferred = p
			break
		}
	}
	if p := NormalizeClaudePlan(a.PlanDisplayName); p != "" {
		if inferred != "" && strings.HasPrefix(inferred, p+" ") {
			return localPlan{Plan: inferred, FromDisplayName: true, AccountKey: accountKey}
		}
		return localPlan{Plan: p, FromDisplayName: true, AccountKey: accountKey}
	}
	if inferred != "" {
		return localPlan{Plan: inferred, AccountKey: accountKey}
	}
	return localPlan{AccountKey: accountKey}
}

// SanitizeClaudeAccountUUID trims and bounds an account uuid, rejecting control characters.
func SanitizeClaudeAccountUUID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return ""
		}
	}
	return s
}

// ClaudeLocalAccountKey hashes the claude:<uuid>[\x00<org>] identity.
func ClaudeLocalAccountKey(accountUUID, orgUUID string) string {
	acct := SanitizeClaudeAccountUUID(accountUUID)
	if acct == "" {
		return ""
	}
	raw := "claude:" + strings.ToLower(acct)
	if org := SanitizeClaudeAccountUUID(orgUUID); org != "" {
		raw += "\x00" + strings.ToLower(org)
	}
	return HashKey(raw)
}

// ApplyClaudeLocalPlan fills or refines a Claude account's Plan/Name without downgrading a more
// specific same-family tier.
func ApplyClaudeLocalPlan(acct *proto.UsageAccount, plan string, fromDisplayName bool, accountKey string) {
	if acct == nil || plan == "" {
		return
	}
	if acct.Plan == "" ||
		strings.HasPrefix(plan, acct.Plan+" ") ||
		(fromDisplayName && !strings.HasPrefix(acct.Plan, plan+" ")) {
		acct.Plan = plan
		acct.Name = ClaudeAccountName(plan)
	}
}

// SanitizeClaudePlanText normalizes whitespace/case and rejects control characters.
func SanitizeClaudePlanText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > ClaudePlanMaxBytes {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return ""
		}
	}
	s = strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// NormalizeClaudePlan canonicalizes a plan display name, dropping generic placeholders.
func NormalizeClaudePlan(raw string) string {
	s := SanitizeClaudePlanText(raw)
	s = strings.TrimPrefix(s, "claude ")
	s = strings.TrimSpace(s)
	switch s {
	case "", "none", "unknown", "default", "null", "ai", "claude":
		return ""
	default:
		return s
	}
}

// NormalizeClaudeTier strips tier prefixes and generic placeholder words.
func NormalizeClaudeTier(raw string) string {
	s := SanitizeClaudePlanText(raw)
	for {
		trimmed := s
		for _, prefix := range []string{"default ", "rate limit tier ", "seat tier ", "tier ", "anthropic ", "claude "} {
			trimmed = strings.TrimPrefix(trimmed, prefix)
		}
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == s {
			break
		}
		s = trimmed
	}
	switch s {
	case "", "none", "unknown", "default", "null", "ai", "claude", "individual", "personal":
		return ""
	default:
		return s
	}
}

// IsClaudeMultiplierWord reports whether w is a numeric multiplier suffix such as "20x".
func IsClaudeMultiplierWord(w string) bool {
	if len(w) < 2 || w[len(w)-1] != 'x' {
		return false
	}
	for i := 0; i < len(w)-1; i++ {
		if w[i] < '0' || w[i] > '9' {
			return false
		}
	}
	return true
}

// ClaudeAccountName renders "Claude <Title Case plan words>", preserving multiplier tokens.
func ClaudeAccountName(plan string) string {
	if plan == "" {
		return "Claude"
	}
	words := strings.Fields(plan)
	for i, w := range words {
		if IsClaudeMultiplierWord(w) {
			continue
		}
		r, size := utf8.DecodeRuneInString(w)
		words[i] = string(unicode.ToUpper(r)) + w[size:]
	}
	return "Claude " + strings.Join(words, " ")
}
