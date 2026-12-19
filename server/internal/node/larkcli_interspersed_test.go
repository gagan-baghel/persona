package node

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestParseLarkCLIInterspersedCommandWords locks the C1 bypass: Cobra/pflag allows flags between the domain,
// resource and verb, so `im --as user +messages-send` must still resolve to /im/+messages-send. Stopping word
// collection at the first flag truncated the route to its domain and let an owner send slip through Full access.
func TestParseLarkCLIInterspersedCommandWords(t *testing.T) {
	risk := larkRisk(func([]string) string { return "" })
	cases := []struct {
		name     string
		args     []string
		wantPath string
		wantUser bool
		wantBot  bool
	}{
		{
			name:     "as between domain and send shortcut",
			args:     []string{"im", "--as", "user", "+messages-send", "--chat-id", "oc_1", "--text", "hi"},
			wantPath: "/im/+messages-send", wantUser: true,
		},
		{
			name:     "as after shortcut still last-wins user",
			args:     []string{"im", "+messages-send", "--as", "bot", "--as", "user", "--text", "hi"},
			wantPath: "/im/+messages-send", wantUser: true,
		},
		{
			name:     "as user before reply shortcut",
			args:     []string{"im", "--as", "user", "+messages-reply", "--message-id", "om_1", "--text", "hi"},
			wantPath: "/im/+messages-reply", wantUser: true,
		},
		{
			name:     "flag between resource and verb in generated form",
			args:     []string{"im", "messages", "--as", "user", "send", "--chat-id", "oc_1"},
			wantPath: "/im/messages/send", wantUser: true,
		},
		{
			name:     "forward with interspersed flags",
			args:     []string{"im", "--as=user", "messages", "om_1", "forward", "--chat-id", "oc_2"},
			wantPath: "/im/messages/om_1/forward", wantUser: true,
		},
		{
			name:     "urgent with flag before verb",
			args:     []string{"im", "messages", "--as", "user", "urgent", "--message-id", "om_1"},
			wantPath: "/im/messages/urgent", wantUser: true,
		},
		{
			name:     "mail send with flag between resource and verb",
			args:     []string{"mail", "--as", "user", "user_mailboxes", "messages", "send"},
			wantPath: "/mail/user_mailboxes/messages/send", wantUser: true,
		},
		{
			name:     "mail reply shortcut interspersed",
			args:     []string{"mail", "--as", "user", "+messages-reply", "--message-id", "m1"},
			wantPath: "/mail/+messages-reply", wantUser: true,
		},
		{
			name:     "drive comment create with flag between words",
			args:     []string{"drive", "--as", "user", "files", "comments", "create", "--file-token", "f1"},
			wantPath: "/drive/files/comments/create", wantUser: true,
		},
		{
			name:     "docs comment create interspersed",
			args:     []string{"docs", "comments", "--as", "user", "create", "--file-token", "f1"},
			wantPath: "/docs/comments/create", wantUser: true,
		},
		// Both parse to the same path. Only the shortcut has method CLI.
		{name: "bot shortcut with interspersed flags", wantPath: "/im/+messages-send", wantBot: true,
			args: []string{"im", "--as", "bot", "+messages-send", "--chat-id", "oc_1", "--text", "hi"}},
		{name: "raw API using shortcut path", wantPath: "/im/+messages-send",
			args: []string{"api", "POST", "/im/+messages-send", "--as", "bot"}},
		{
			name:     "bool flag between words does not consume the verb",
			args:     []string{"im", "--json", "+messages-send", "--as", "user"},
			wantPath: "/im/+messages-send", wantUser: true,
		},
		{
			name:     "known value flag with equals between words",
			args:     []string{"im", "--as=user", "+messages-send", "--text=hi"},
			wantPath: "/im/+messages-send", wantUser: true,
		},
		{
			name:     "read family stays non-send with interspersed flags",
			args:     []string{"base", "--as", "user", "+record-list", "--app-token", "b1"},
			wantPath: "/base/+record-list", wantUser: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, deny, ok := parseLarkCLIArgsWithOpts(tc.args, risk, larkDownloadOpts{}, true)
			if !ok || deny != "" {
				t.Fatalf("parse ok=%v deny=%q, want classified", ok, deny)
			}
			if c.Path != tc.wantPath {
				t.Fatalf("path = %q, want %q (words lost to interspersed flags)", c.Path, tc.wantPath)
			}
			if got := larkCallUserMessageSend(c); got != tc.wantUser {
				t.Fatalf("larkCallUserMessageSend = %v, want %v", got, tc.wantUser)
			}
			if got := larkCallBotExempt(c); got != tc.wantBot {
				t.Fatalf("larkCallBotExempt = %v, want %v", got, tc.wantBot)
			}
		})
	}
}

// An unrecognized leading option keeps the old fail-closed behavior: the command path cannot be trusted.
func TestParseLarkCLIUnknownLeadingOptionUnclassified(t *testing.T) {
	risk := larkRisk(func([]string) string { return "" })
	if _, _, ok := parseLarkCLIArgsWithOpts([]string{"--weird", "x", "wiki", "spaces", "get_node"}, risk, larkDownloadOpts{}, false); ok {
		t.Fatal("unknown leading option must remain unclassified")
	}
}

// TestGateCallDecodesCanonicalRoute locks H1: a percent-encoded send suffix decodes to the canonical route the
// proxy forwards, while traversal/ambiguous routes stay rejected and are flagged as suspected outbound so Full
// access cannot auto-approve them.
func TestGateCallEncodedAndTraversalRoutes(t *testing.T) {
	g := olCfg().Gates[0]
	t.Run("encoded suffix decodes and classifies", func(t *testing.T) {
		for _, raw := range []string{
			"/conversations/c1/%6dessages",
			"/conversations/c1/%4dessages",
			"/open-apis/im/v1/%6dessages",
		} {
			c, _, ok := parseGateCall(g, []string{"POST", raw, `{"text":"hi"}`}, nil, nil, t.TempDir(), nil)
			if !ok {
				t.Fatalf("%s: parse rejected a valid encoded route", raw)
			}
			if !larkCallOutboundMessage(c) {
				t.Fatalf("%s decoded path %q must classify as outbound", raw, c.Path)
			}
		}
	})
	t.Run("traversal stays rejected but suspects outbound", func(t *testing.T) {
		for _, raw := range []string{
			"/docx/../conversations/c1/messages",
			"/conversations/c1/%2e%2e/messages",
			"/conversations/c1/%2fmessages",
		} {
			if _, _, ok := parseGateCall(g, []string{"POST", raw}, nil, nil, t.TempDir(), nil); ok {
				t.Fatalf("%s must be rejected by validateGateProxyPath", raw)
			}
			if !gateRawRouteSuspectsOutbound("POST", raw) {
				t.Fatalf("%s must be suspected outbound for fail-closed approval", raw)
			}
		}
	})
	t.Run("encoded read is not suspected outbound", func(t *testing.T) {
		if gateRawRouteSuspectsOutbound("GET", "/conversations/c1/threads") {
			t.Fatal("a read route must not be flagged as outbound")
		}
	})
}

// TestBotSendCardNeverNamesARouteAlwaysKey locks the actor-reuse hardening: the session Always key is route-only
// (larkPattern drops --as), so even the documented --as bot send must not be remembered as an Always key that a
// later --as user call of the same shortcut could replay. The bot shortcut still auto-approves in Full access.
func TestBotSendCardNeverNamesARouteAlwaysKey(t *testing.T) {
	needsLarkGate(t)
	n, fh, _, work := newBypassScriptPolicyTestNode(t, proto.CommandGatePolicy{}, proto.ModeDefault, false)
	res := autoApproveCheck(t, n, work, `lark-cli im +messages-send --as bot --chat-id oc_1 --text hi --json`)
	cards := fh.interactions()
	if len(cards) != 1 || res.decision == "allow" {
		t.Fatalf("default-mode bot send: decision=%q cards=%d, want one card", res.decision, len(cards))
	}
	for _, card := range cards {
		if len(card.AlwaysKeys) != 0 || len(card.FamilyKeys) != 0 {
			t.Fatalf("bot send card must not offer a reusable route/family key: always=%v family=%v", card.AlwaysKeys, card.FamilyKeys)
		}
	}
}

// TestFullAccessInterspersedAndEncodedSendsStillConfirm is the end-to-end red line for C1/H1: every obfuscated
// owner-send spelling raises exactly one card and offers no persistent key in Full access.
func TestFullAccessInterspersedAndEncodedSendsStillConfirm(t *testing.T) {
	needsLarkGate(t)
	cases := []string{
		`lark-cli im --as user +messages-send --chat-id oc_1 --text hi`,
		`lark-cli im messages --as user send --chat-id oc_1`,
		`lark-cli mail --as user user_mailboxes messages send`,
		`lark-cli drive --as user files comments create`,
		// Real lark-cli 1.0.100 comment/reply/share/urgent spellings (review #28424).
		`lark-cli drive +add-comment --doc d1 --content hi`,
		`lark-cli drive +add-reply --comment c1 --content hi`,
		`lark-cli drive file.comments create_v2 --file-token f1`,
		`lark-cli okr +comment-create --cycle c1 --content hi`,
		`lark-cli task +comment --task t1 --content hi`,
		`lark-cli mail +share-to-chat --message-id m1 --chat-id oc_1`,
		`lark-cli im messages urgent_app --message-id om_1`,
		`lark-cli apps +chat --app a1 --message hi`,
		`ol POST /conversations/c1/%6dessages '{"text":"hi"}'`,
		`ol POST /conversations/c1/%4dessages '{"text":"hi"}'`,
		`ol POST /docx/../conversations/c1/messages '{"text":"hi"}'`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			n, fh, _, work := newBypassScriptPolicyTestNode(t, proto.CommandGatePolicy{}, proto.ModeBypass, false)
			res := autoApproveCheck(t, n, work, cmd)
			cards := fh.interactions()
			if len(cards) != 1 || res.decision == "allow" {
				t.Fatalf("decision=%q cards=%d, want one confirmation card", res.decision, len(cards))
			}
			for _, card := range cards {
				if len(card.AlwaysKeys) != 0 || len(card.FamilyKeys) != 0 {
					t.Fatalf("obfuscated send card must offer no persistent key: always=%v family=%v", card.AlwaysKeys, card.FamilyKeys)
				}
			}
		})
	}
}
