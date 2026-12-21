package larkgateport

import (
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

func CredentialExposure(gates []proto.CommandGate, command string) (gate proto.CommandGate, secret string, denied bool) {
	for _, gate := range gates {
		for _, name := range gate.Secret {
			if name != "" && strings.Contains(command, name) {
				return gate, name, true
			}
		}
	}
	return proto.CommandGate{}, "", strings.Contains(command, "/proc/") && strings.Contains(command, "environ")
}

func DirectTarget(gates []proto.CommandGate, text string) (proto.CommandGate, bool) {
	for _, gate := range gates {
		base := gate.Env[gate.BaseEnv]
		if _, address, found := strings.Cut(base, "://"); found {
			base = address
		}
		host, _, _ := strings.Cut(base, "/")
		if host != "" && strings.Contains(text, host) || gate.PathPrefix != "" && strings.Contains(text, gate.PathPrefix) {
			return gate, true
		}
	}
	return proto.CommandGate{}, false
}

func DeniedCurlFlag(flag string) bool {
	switch flag {
	case "-v", "--verbose", "--trace", "--trace-ascii", "--trace-time", "-K", "--config", "--libcurl", "-w", "--write-out", "-D", "--dump-header":
		return true
	}
	return false
}

// larkConfigPathRe matches lark-cli's credential and configuration directories (~/.lark-cli and
// ~/.config/lark-cli), including variable-concatenated prefixes (e.g. $S.lark-cli, ${S}.config/lark-cli)
// and redundant slashes or dot segments (e.g. .config//lark-cli, .config/./lark-cli), whether followed by
// '/', whitespace, quotes, shell separators, or end of string.
var larkConfigPathRe = lazyre.New(`(?:\.lark-cli|\.config(?:/+\.)*/+lark-cli)(?:$|[^A-Za-z0-9_-])`)

// MentionsConfigPath reports whether s references lark-cli's credential/configuration directory,
// preserving the original .lark-cli/ substring and .lark-cli suffix checks alongside larkConfigPathRe.
func MentionsConfigPath(s string) bool {
	return strings.Contains(s, ".lark-cli/") || strings.HasSuffix(s, ".lark-cli") || larkConfigPathRe.MatchString(s)
}

// SafeReadOnlyPath checks literal input paths for projections and substitutions.
// The caller also enforces the session's filesystem restrictions.
func SafeReadOnlyPath(p string) bool {
	if p == "" || strings.ContainsAny(p, "\x00$`*?[]{}") {
		return false
	}
	if strings.HasPrefix(p, "~") && p != "~" && !strings.HasPrefix(p, "~/") {
		return false // reject ~otheruser
	}
	slash := filepath.ToSlash(p)
	lower := strings.ToLower(slash)
	if MentionsConfigPath(p) || (strings.Contains(lower, "/proc/") && strings.Contains(lower, "environ")) {
		return false
	}
	// Reject parent-directory traversal segments.
	for _, seg := range strings.Split(lower, "/") {
		if seg == ".." {
			return false
		}
		if seg == ".env" || strings.HasPrefix(seg, ".env.") || strings.HasSuffix(seg, ".env") {
			return false
		}
		switch seg {
		case ".config", ".ssh", ".aws", ".kube", ".docker", ".gnupg",
			".netrc", ".npmrc", ".pypirc", "hub.json",
			"credentials", "secrets", "id_rsa", "id_ed25519":
			return false
		}
		if strings.Contains(seg, "secret") || strings.Contains(seg, "credential") ||
			strings.Contains(seg, "token") || strings.HasSuffix(seg, ".pem") || strings.HasSuffix(seg, ".key") {
			return false
		}
	}
	if strings.HasPrefix(lower, "/etc/shadow") || strings.HasPrefix(lower, "/etc/gshadow") {
		return false
	}
	return true
}
