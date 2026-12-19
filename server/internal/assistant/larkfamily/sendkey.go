// Package larkfamily owns the manager-side halves of the Lark command-family grant (#28424): the route-shape
// backstop that keeps an outbound send/comment/mail key out of session Always keys, the family-card predicates, and
// the two-scope resolution/persistence against the session and global-family stores. It is a pure library over the
// store interfaces so the assistant root package only wires it; the root package is under a line/file ratchet and
// new behaviour belongs here (docs/server/architecture.md, "The assistant root package").
//
//persona:layer library
package larkfamily

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// The owner-message-send red line is enforced at the node classifier, which is the only layer with the full Lark
// action taxonomy. The manager nevertheless keeps a small route-shape backstop for the session "Always allow"
// keys (`lark:<METHOD> <pattern>`) it persists and honours: an older node, a mixed card or a legacy row must not be
// able to turn an outbound send/comment/mail route into a reusable session grant (#28424). Family keys
// (`lark-cli:<domain>`) are coarse and are only ever attached to non-emit cards by the node; a send card carries
// none, so they need no route parsing here.

var (
	// sendKeyHTTP matches blanked OpenAPI/gate routes that emit a message, reply, forward or comment. The ids are
	// already "*" by the time a key is stored, but the patterns tolerate literal segments too.
	sendKeyHTTP          = lazyre.New(`^lark:(?:POST|PUT|PATCH) /(?:(?:open-apis/)?(?:im|conversations|mail[a-z_]*|drive|docs|docx)/).*(?:messages|message|comments?|replies|reply|forward|send|urgent)(?:/|$)`)
	sendKeyConversations = lazyre.New(`^lark:(?:POST|PUT|PATCH) /conversations/[^/]+/(?:messages|files|images)(?:/|$)`)
	sendKeyMailSend      = lazyre.New(`^lark:(?:POST|PUT|PATCH) /.*(?:mail|mailboxes).*/(?:send|reply|forward)(?:/|$)`)
	// sendKeyHTTPComment mirrors the node's domain-agnostic generic comment rule: task/okr/base and every other
	// OpenAPI domain can carry comment/replies write routes, and a legacy session key for one must be stripped too.
	sendKeyHTTPComment = lazyre.New(`^lark:(?:POST|PUT|PATCH) /.*(?:comments?|replies?)(?:/|$)`)
	// sendKeyCLIExact matches the precise IM/mail shortcut and terminal action shapes (the underscore boundary keeps
	// `send_status`/`send_as` reads from matching). Message *creation* is handled in cliSendKey so a `chats/create`
	// (group creation) or mail draft create is not mistaken for a send.
	sendKeyCLIExact = lazyre.New(`^lark:CLI /(?:im|mail)/.*(?:\+[^/]*(?:send|reply|forward)|/(?:send|reply|forward|urgent(?:[_-][a-z]+)?)(?:/|$))`)
)

// IsSendKey reports whether one session Always key names an owner outbound message/comment/mail action. It is
// intentionally conservative: a route the patterns do not recognise is left to the node's classifier, but the CLI
// net mirrors the node/module emit taxonomy closely enough to catch the real lark-cli surface.
func IsSendKey(key string) bool {
	if !strings.HasPrefix(key, "lark:") {
		return false
	}
	rest := strings.TrimPrefix(key, "lark:")
	method, path, ok := strings.Cut(rest, " ")
	if !ok {
		return false
	}
	if method == "CLI" {
		if sendKeyCLIExact.MatchString(key) {
			return true
		}
		return cliSendKey(path)
	}
	for _, re := range []*lazyre.Regexp{sendKeyHTTP, sendKeyConversations, sendKeyMailSend, sendKeyHTTPComment} {
		if re.MatchString(key) {
			return true
		}
	}
	return false
}

// cliSendKey catches the cross-domain comment/reply/reaction and mail-share shapes the exact IM regex does not name
// (drive/okr/task shortcut verbs and dotted resources such as file.comments/create_v2). It is the manager-side
// mirror of the lark module's IsOutboundEmit net.
func cliSendKey(path string) bool {
	tokens := keyTokens(path)
	if len(tokens) == 0 {
		return false
	}
	if hasShareChat(tokens) {
		return true
	}
	// `apps +chat` sends a message into an app session; the bare two-token route is exact.
	if len(tokens) == 2 && tokens[0] == "apps" && tokens[1] == "chat" {
		return true
	}
	// IM message creation/reply/edit under the messages resource (not chats/create group creation). patch/update
	// mirror the node taxonomy's typed edit verbs (`im messages patch` updates a sent card in the real CLI).
	if tokens[0] == "im" && hasNoun(tokens, "message", "messages") {
		for _, t := range tokens {
			if t == "create" || t == "reply" || t == "send" || t == "forward" || t == "edit" || t == "patch" || t == "update" {
				return true
			}
		}
	}
	// Mail shortcut send/reply/forward verbs and a terminal typed action.
	if tokens[0] == "mail" {
		if strings.Contains(path, "/+") {
			for _, t := range tokens {
				if t == "send" || t == "reply" || t == "forward" {
					return true
				}
			}
		}
		switch tokens[len(tokens)-1] {
		case "send", "reply", "forward":
			return true
		}
	}
	// Comments/replies and reactions: a noun without a read/delete verb fails closed.
	if hasNoun(tokens, "comment", "comments", "reply", "replies", "replys") ||
		hasNoun(tokens, "reaction", "reactions", "react") {
		if hasReadOrDelete(tokens) {
			return false
		}
		return true
	}
	return false
}

func keyTokens(path string) []string {
	p := strings.ToLower(strings.Trim(path, "/"))
	// Drop a trailing query/fragment first: it is not part of the route and tokenizing it could either erase the
	// terminal noun (`comment?x=1`) or inject a veto word from a value (`?note=delete`).
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var tokens []string
	for seg := range strings.SplitSeq(p, "/") {
		for _, part := range strings.FieldsFunc(seg, func(r rune) bool {
			return r == '+' || r == '-' || r == '.' || r == '_'
		}) {
			if part != "" {
				tokens = append(tokens, part)
			}
		}
	}
	return tokens
}

func hasNoun(tokens []string, nouns ...string) bool {
	for _, t := range tokens {
		if slices.Contains(nouns, t) {
			return true
		}
	}
	return false
}

func hasShareChat(tokens []string) bool {
	for i, t := range tokens {
		if t != "share" {
			continue
		}
		for _, u := range tokens[i+1:] {
			if u == "chat" || u == "card" || u == "message" {
				return true
			}
		}
	}
	return false
}

func hasReadOrDelete(tokens []string) bool {
	for _, t := range tokens {
		switch t {
		case "list", "get", "detail", "details", "query", "search", "info", "retrieve", "read",
			"count", "status", "mget", "export", "preview", "check",
			"delete", "remove", "trash", "recall", "destroy":
			return true
		}
	}
	return false
}

// WithoutSendKeys drops every outbound-send session key. The returned slice is a new slice when anything was
// removed so the caller's card/key array is never mutated.
func WithoutSendKeys(keys []string) []string {
	kept := make([]string, 0, len(keys))
	removed := false
	for _, k := range keys {
		if IsSendKey(k) {
			removed = true
			continue
		}
		kept = append(kept, k)
	}
	if !removed {
		return keys
	}
	return kept
}

// CardHasSendKey reports whether a card still carries an outbound-send session key. Such a card can never be
// auto-answered from an Always grant: doing so on the strength of its other keys would release the send too.
func CardHasSendKey(keys []string) bool {
	return slices.ContainsFunc(keys, IsSendKey)
}
