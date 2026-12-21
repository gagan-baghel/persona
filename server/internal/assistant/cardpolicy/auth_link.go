package cardpolicy

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// authLinkURLRe matches an http(s) URL without trailing punctuation. The character
// class mirrors the shared assistant URL scanner, including CJK punctuation that
// often terminates a pasted link. The CJK punctuation is literal matching data.
var authLinkURLRe = lazyre.New(`https?://[^\s<>()\[\]"'，。；、）]+`) // i18n-ignore: CJK URL terminators matched from real pasted links

// authLinkMarkers are URL path/host fragments that identify an external login,
// OAuth or SSO authorization endpoint.
var authLinkMarkers = []string{
	"/auth/", "oauth", "/authorize", "auth-state=",
	"verification_uri", "device_code", "user_code", "/sso/", "sso.",
	"/login", "/signin", "passport.", "/authen/",
}

// authLinkHints are textual hints that an auth prompt asks the owner to complete in
// a browser. The CJK entries match real third-party prompts and are data, not prose.
var authLinkHints = []string{
	"\u6388\u6743\u94fe\u63a5", "\u5b8c\u6210\u6388\u6743", "\u6d4f\u89c8\u5668\u6253\u5f00", "\u626b\u7801\u767b\u5f55", "open in browser", "complete authorization", "sign in", // i18n-ignore: matched against external auth prompt
}

// OwnerAuthLinkQuestion reports whether ix asks the owner to open an external login /
// OAuth / SSO authorization URL. Supervisors cannot complete browser authentication
// for the user, and auth links often have a short TTL, so such question and terminal
// dialog cards go straight to the owner instead of being held or auto-delegated.
// Permissions (IxPermission) are intentionally excluded.
func OwnerAuthLinkQuestion(ix proto.Interaction) bool {
	if ix.Kind != proto.IxQuestion && ix.Kind != proto.IxScreen {
		return false
	}
	var parts []string
	if ix.Summary != "" {
		parts = append(parts, ix.Summary)
	}
	if ix.Reason != "" {
		parts = append(parts, ix.Reason)
	}
	for _, q := range ix.Questions {
		parts = append(parts, q.Header, q.Question)
		for _, o := range q.Options {
			parts = append(parts, o.Label, o.Description)
		}
	}
	if ix.Dialog != nil {
		parts = append(parts, ix.Dialog.Question, ix.Dialog.Detail, ix.Dialog.Description, ix.Dialog.Command)
		for _, o := range ix.Dialog.Options {
			parts = append(parts, o.Label)
		}
	}
	joined := strings.Join(parts, "\n")
	urls := authLinkURLRe.FindAllString(joined, -1)
	if len(urls) == 0 {
		return false
	}
	for _, u := range urls {
		lu := strings.ToLower(u)
		for _, marker := range authLinkMarkers {
			if strings.Contains(lu, marker) {
				return true
			}
		}
	}
	lower := strings.ToLower(joined)
	for _, hint := range authLinkHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}
