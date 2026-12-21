package sessionsearch

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/chatsearch/searchtext"
	"github.com/nwverse/persona/server/internal/proto"
)

// HitFor must drop a hit whose matched word falls inside a span transcript.SanitizeShareText replaces: the
// search must never answer "this token is in session X" (docs/plans/plan-session-search.md "Privacy and
// redaction"). Each case is one secret shape share_sanitize.go redacts, with the query landing inside it.
func TestHitForDropsHitsInsideEverySecretShape(t *testing.T) {
	cases := []struct {
		name, text, query string
	}{
		{"sk- token", "use the key sk-abcdefghijklmnopqrstuvwxyz123456 to call it", "abcdefghijklmnopqrstuvwxyz123456"},
		{"github token", "token ghp_0123456789abcdefABCDEF0123 in the env", "0123456789abcdefABCDEF0123"},
		{"bearer header", "curl -H 'Authorization: Bearer abc.def.ghi' https://example.com", "abc.def.ghi"},
		{"private key block", "backup:\n-----BEGIN RSA PRIVATE KEY-----\nMIIBogIBAAJ...\n-----END RSA PRIVATE KEY-----\ndone", "miibogibaaj"},
		{"password assignment", `password="synthetic-password-value" sent to the server`, "synthetic-password-value"},
		{"env assignment", "DB_PASSWORD=8675309 was rotated", "8675309"},
		{"url credential", "fetch https://me:synthetic-password@example.test/?token=synthetic-token now", "synthetic-password"},
		{"slack token", "found slack xoxb-1234567890-synthetic-value in the log", "1234567890-synthetic-value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			words := searchtext.Words(c.query)
			if len(words) == 0 {
				t.Fatalf("query %q folds to no words", c.query)
			}
			snippet, _, ok := HitFor(c.text, words)
			if ok {
				t.Fatalf("HitFor kept a hit inside a redacted %s: snippet=%q", c.name, snippet)
			}
		})
	}
}

// A query word elsewhere in the same item, away from any secret, still gets a hit, and the secret itself never
// appears in the snippet even though it is nowhere near the match: SanitizeShareText runs over the whole text
// before searchtext.Snippet ever cuts a window.
func TestHitForKeepsHitsAwayFromSecretsAndNeverShowsThem(t *testing.T) {
	text := "the login page fix is done. Authorization: Bearer abc.def.ghi was rotated afterwards"
	words := searchtext.Words("login page fix")
	snippet, ranges, ok := HitFor(text, words)
	if !ok {
		t.Fatalf("HitFor dropped a hit that never touches the secret")
	}
	if len(ranges) == 0 {
		t.Fatalf("HitFor returned no match ranges for %q", snippet)
	}
	if strings.Contains(snippet, "abc.def.ghi") {
		t.Fatalf("snippet still carries the bearer token: %q", snippet)
	}
}

// ItemText is what sessions.search indexes from one item: the chat's own words by default
// (searchtext.IndexText), and with includeTools the tool name plus proto.RedactArgs's redaction of tool_input, or
// the tool's own output text. Without includeTools a tool item gives nothing to search at all.
func TestItemTextToolsOnlyWithIncludeTools(t *testing.T) {
	call := proto.Item{Kind: proto.KindToolUse, Role: "assistant", ToolName: "Bash", ToolInput: []byte(`{"command":"echo hi","api_key":"synthetic-tool-key"}`)}
	if _, _, ok := ItemText(call, false); ok {
		t.Fatal("a tool_use item must give no searchable text without include_tools")
	}
	text, role, ok := ItemText(call, true)
	if !ok || role != "tool" {
		t.Fatalf("ItemText(includeTools=true) = (%q, %q, %v)", text, role, ok)
	}
	if strings.Contains(text, "synthetic-tool-key") {
		t.Fatalf("proto.RedactArgs did not redact the tool input before indexing: %q", text)
	}
	if !strings.Contains(text, "Bash") {
		t.Fatalf("ItemText dropped the tool name: %q", text)
	}

	result := proto.Item{Kind: proto.KindToolResult, Role: "user", Text: "exit 0: wrote the retry budget fix"}
	if _, _, ok := ItemText(result, false); ok {
		t.Fatal("a tool_result item must give no searchable text without include_tools")
	}
	text, role, ok = ItemText(result, true)
	if !ok || role != "tool" || !strings.Contains(text, "retry budget fix") {
		t.Fatalf("ItemText(tool_result, includeTools=true) = (%q, %q, %v)", text, role, ok)
	}
}

// Thinking and image items are never searchable, include_tools or not: sessions.search only ever looks at the
// user's and the assistant's own words, and (opt in) tool names, input and output.
func TestItemTextNeverIndexesThinkingOrImages(t *testing.T) {
	for _, it := range []proto.Item{
		{Kind: proto.KindThinking, Role: "assistant", Text: "the plan is to check RELAY_RETRY_BUDGET"},
		{Kind: proto.KindImage, Role: "user"},
	} {
		if _, _, ok := ItemText(it, true); ok {
			t.Fatalf("ItemText must never index kind %q", it.Kind)
		}
	}
}
