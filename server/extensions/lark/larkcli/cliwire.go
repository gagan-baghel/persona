package larkcli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

var versionPattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:lark-cli\s+version\s+|version\s+)([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)`)
})

func parseVersion(s string) string {
	match := versionPattern().FindStringSubmatch(s)
	if len(match) == 2 {
		return match[1]
	}
	return ""
}

func CompareVersion(a, b string) int {
	parse := func(s string) [3]int {
		var v [3]int
		base := strings.SplitN(s, "-", 2)[0]
		parts := strings.Split(base, ".")
		for i := 0; i < len(parts) && i < len(v); i++ {
			_, _ = fmt.Sscan(parts[i], &v[i])
		}
		return v
	}
	va, vb := parse(a), parse(b)
	for i := range va {
		if va[i] < vb[i] {
			return -1
		}
		if va[i] > vb[i] {
			return 1
		}
	}
	return 0
}

func DecodeData(raw []byte, out any) error {
	data, err := UnwrapData(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func UnwrapData(raw []byte) (json.RawMessage, error) {
	var env map[string]json.RawMessage
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if data, ok := env["data"]; ok && len(data) > 0 && string(data) != "null" {
		return data, nil
	}
	return raw, nil
}

// FailureKind is the portable subset of the host's CLI error categories.
type FailureKind struct{ code string }

// String names the CLI failure category. The host maps it to its own error contract.
func (k FailureKind) String() string { return k.code }

const (
	kindStalePageToken    = "stale_page_token"
	kindBotNotInChat      = "bot_not_in_chat"
	kindMissingPermission = "missing_permission"
	kindRateLimited       = "rate_limited"
	kindExpired           = "expired"
	kindNotLoggedIn       = "not_logged_in"
	kindOther             = "other"
)

func (k FailureKind) Valid() bool {
	switch k.code {
	case kindStalePageToken, kindBotNotInChat, kindMissingPermission, kindRateLimited, kindExpired, kindNotLoggedIn, kindOther:
		return true
	}
	return false
}

type sourceType struct{ value string }

func (t *sourceType) UnmarshalText(text []byte) error {
	t.value = string(text)
	return nil
}

func (t sourceType) Valid() bool {
	switch strings.ToLower(t.value) {
	case "validation", "permission", "rate_limit", "authentication", "api":
		return true
	}
	return false
}

type sourceSubtype struct{ value string }

func (s *sourceSubtype) UnmarshalText(text []byte) error {
	s.value = string(text)
	return nil
}

func (s sourceSubtype) Valid() bool {
	switch strings.ToLower(s.value) {
	case "missing_scope", "permission_denied", "forbidden", "not_found", "resource_not_found", "document_not_found",
		"rate_limited", "too_many_requests", "token_expired", "not_logged_in", "unauthorized", "expired", "invalid_argument":
		return true
	}
	return false
}

// ClassifyFailure returns only a category and missing scopes. A diagnostic
// recognized by the host takes precedence over free-form fallback text.
func ClassifyFailure(result Result, hasDiagnostic bool) (FailureKind, []string) {
	const stalePageTokenCode = "1020"
	var stalePageTokenText bool
	for _, raw := range [][]byte{result.stdout, result.stderr} {
		if len(raw) == 0 {
			continue
		}
		var env struct {
			Code  json.RawMessage `json:"code"`
			Msg   string          `json:"msg"`
			Error struct {
				Code           json.RawMessage `json:"code"`
				Type           sourceType      `json:"type"`
				Subtype        sourceSubtype   `json:"subtype"`
				Message        string          `json:"message"`
				MissingScopes  []string        `json:"missing_scopes"`
				MissingScopes2 []string        `json:"missingScopes"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &env) != nil {
			stalePageTokenText = stalePageTokenText || stalePageTokenMessage(strings.ToLower(string(raw)))
			continue
		}
		// A numeric stale-cursor code remains authoritative even when the CLI labels the failure validation;
		// other validation text is skipped because it can quote the reply body.
		if ErrorCode(env.Code) == stalePageTokenCode || ErrorCode(env.Error.Code) == stalePageTokenCode {
			return FailureKind{kindStalePageToken}, nil
		}
		if env.Error.Type.value == "validation" {
			continue
		}
		words := strings.ToLower(env.Msg + " " + env.Error.Message + " " + env.Error.Subtype.value)
		if strings.Trim(string(env.Code), `"`) == "230002" || strings.Trim(string(env.Error.Code), `"`) == "230002" ||
			strings.Contains(words, "bot not in the chat") || strings.Contains(words, "bot is not in the group") ||
			strings.Contains(words, "bot_not_in_chat") {
			return FailureKind{kindBotNotInChat}, nil
		}
		var sub, typ string
		if env.Error.Type.Valid() {
			typ = strings.ToLower(env.Error.Type.value)
		}
		if env.Error.Subtype.Valid() {
			sub = strings.ToLower(env.Error.Subtype.value)
		}
		switch {
		case sub == "missing_scope" || sub == "permission_denied" || sub == "forbidden" || sub == "not_found" || sub == "resource_not_found" || sub == "document_not_found" || typ == "permission":
			scopes := append(env.Error.MissingScopes, env.Error.MissingScopes2...)
			if len(scopes) == 0 {
				scopes = ScopesFromMessage(env.Error.Message)
			}
			return FailureKind{kindMissingPermission}, scopes
		case sub == "rate_limited" || sub == "too_many_requests" || typ == "rate_limit":
			return FailureKind{kindRateLimited}, nil
		case sub == "token_expired" || sub == "not_logged_in" || sub == "unauthorized" || typ == "authentication":
			if sub == "token_expired" || sub == "expired" {
				return FailureKind{kindExpired}, nil
			}
			return FailureKind{kindNotLoggedIn}, nil
		case stalePageTokenMessage(words):
			return FailureKind{kindStalePageToken}, nil
		case sub == "expired":
			return FailureKind{kindExpired}, nil
		}
	}
	if hasDiagnostic {
		return FailureKind{kindOther}, nil
	}
	text := strings.ToLower(string(result.stdout) + "\n" + string(result.stderr))
	switch {
	case stalePageTokenText:
		return FailureKind{kindStalePageToken}, nil
	case strings.Contains(text, "missing scope") || strings.Contains(text, "missing_scope"):
		return FailureKind{kindMissingPermission}, ScopesFromMessage(text)
	case strings.Contains(text, "rate limit") || strings.Contains(text, "too many requests"):
		return FailureKind{kindRateLimited}, nil
	case ContainsAny(text, "token_expired", "token expired", "token has expired", "token is expired",
		"login expired", "login has expired", "login is expired"):
		return FailureKind{kindExpired}, nil
	case strings.Contains(text, "not found") || strings.Contains(text, "does not exist"):
		return FailureKind{kindMissingPermission}, nil
	case strings.Contains(text, "not logged in") || strings.Contains(text, "not signed in"):
		return FailureKind{kindNotLoggedIn}, nil
	}
	return FailureKind{}, nil
}

func stalePageTokenMessage(text string) bool {
	return ContainsAny(text, "page_token", "page token", "page-token", "pagetoken") &&
		ContainsAny(text, "invalid", "expired")
}

func ScopesFromMessage(message string) []string {
	lower := strings.ToLower(message)
	const marker = "missing required scope(s):"
	index := strings.Index(lower, marker)
	if index < 0 {
		return nil
	}
	value := message[index+len(marker):]
	if end := strings.IndexAny(value, "\r\n"); end >= 0 {
		value = value[:end]
	}
	if end := strings.IndexAny(value, "\"}"); end >= 0 {
		value = value[:end]
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	seen := make(map[string]bool, len(parts))
	out := parts[:0]
	for _, scope := range parts {
		scope = strings.TrimSpace(scope)
		if scope != "" && !seen[scope] {
			out = append(out, scope)
			seen[scope] = true
		}
	}
	return out
}

func ErrorCode(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var num int64
	if json.Unmarshal(raw, &num) == nil {
		return fmt.Sprint(num)
	}
	return strings.Trim(s, `"`)
}

func HasJSONError(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != `""` && s != "false" && s != "{}"
}

func ContainsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
