package telemetry

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

var update = flag.Bool("update", false, "rewrite testdata/allowlist.txt")

// The allowlist file is every name telemetry may send: a new span, metric or attribute key changes it, so the PR that
// adds one shows it.
func TestAllowlistFile(t *testing.T) {
	path := filepath.Join("testdata", "allowlist.txt")
	got := allowlist()
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("the allowlist changed; if that is meant, rerun with -update and let review see the diff.\ngot:\n%s\nwant:\n%s",
			got, want)
	}
}

// Placeholders for what must never leave, built here so the repository holds no such value whole.
var (
	machine     = "alices-macbook-pro"
	hostName    = machine + ".example.net"
	userName    = "alice"
	ghToken     = "ghp_" + strings.Repeat("Q7x", 12)
	jwt         = "eyJ" + strings.Repeat("hbGciOi", 2) + "." + "eyJ" + strings.Repeat("zdWIiOi", 2) + "." + "c2lnbmF0dXJl"
	apiKey      = "sk-" + strings.Repeat("proj9", 8)
	mailAddr    = userName + ".smith@example.com"
	ipv4        = "192.0." + "2.41"
	ipv6        = "2001:db8:" + "85a3::8a2e:370:7334"
	phone       = "+1 415-555-" + "0100"
	chatEnglish = "Can we move dinner with Grace to Kyoto on Friday?"
	chatChinese = "明天下午三点在京都和小林见面"
)

// What a program's log could say, each line with something private in it, in the forms Persona's code writes them.
var privateLines = []string{
	`assistant: turn failed for "` + chatEnglish + `": model overloaded`,
	`assistant: reply ` + `"{\"text\":\"` + chatEnglish + `\"}"` + ` not delivered`,
	"hub: inbox item " + chatChinese + " dropped",
	"assistant: title 「" + chatChinese + "」 too long",
	`node: open /Users/` + userName + `/projects/secret-plan/notes.md: permission denied`,
	`node: open C:\Users\` + userName + `\Documents\secret-plan.docx failed`,
	"node: session ~/code/secret-plan/main.go exited",
	"node: cwd /home/" + userName + "/secret-plan",
	"extmgr: mail sync for " + mailAddr + " failed: 535 authentication",
	"hub: relay token=" + ghToken + " rejected",
	"hub: Authorization: Bearer " + jwt,
	"assistant: provider said invalid api_key: " + apiKey,
	"hub: dial " + hostName + ":7180 failed",
	"hub: link from " + machine + " closed",
	"node: connected to " + ipv4 + ":443 and [" + ipv6 + "]:443",
	"hub: POST https://" + hostName + "/v1/traces?token=" + ghToken + " -> 401",
	"channel: message from " + phone + " dropped",
	"lark: chat 7291045563821 not found",
}

// What none of the lines may still hold once they leave.
var neverLeaves = []string{userName, machine, "secret-plan", "example.net", "example.com", ghToken, jwt, apiKey,
	ipv4, ipv6, "0100", "7291045563821", "dinner", "Grace", "Kyoto", "Friday", "京都", "小林", "明天", "Documents",
	"projects", "notes.md", "main.go"}

// Home-directory paths, emails, tokens, machine names and conversation go through the egress and none of it comes
// out, while the line still says what happened.
func TestNothingPrivateLeaves(t *testing.T) {
	e := NewEgress(hostName, userName)
	for _, line := range privateLines {
		got := e.Text(line)
		for _, secret := range neverLeaves {
			if strings.Contains(strings.ToLower(got), strings.ToLower(secret)) {
				t.Errorf("%q leaves as %q: %q is in it", line, got, secret)
			}
		}
		if prefix, _, _ := strings.Cut(line, ":"); !strings.HasPrefix(got, prefix+":") {
			t.Errorf("%q leaves as %q: its component is gone", line, got)
		}
	}
	plain := "hub: relay reconnect failed after 3 tries (dial timeout)"
	if got := e.Text(plain); got != plain {
		t.Errorf("a line with nothing private changed: %q -> %q", plain, got)
	}
}

// A long line is cut to TextMost characters; a nil Egress lets no text through.
func TestTextIsCut(t *testing.T) {
	got := NewEgress().Text("hub: " + strings.Repeat("retry ", 100))
	if n := utf8.RuneCountInString(got); n != TextMost {
		t.Errorf("%d characters, want %d", n, TextMost)
	}
	var none *Egress
	if got := none.Text("hub: started"); got != "" {
		t.Errorf("nil Egress let %q through", got)
	}
}

// Attributes leave only under listed keys and with values of their key's kind: no machine name, path, email or free
// text under a token key, no path under a route key, nothing under a key the allowlist lacks.
func TestAttributesLeaveOnlyAsListed(t *testing.T) {
	e := NewEgress(hostName, userName)
	strs := []struct {
		key, value string
		ok         bool
	}{
		{"service.name", "persona-hub", true},
		{"service.name", "persona-" + machine, false},
		{"service.version", "v1.42.0+build.7", true},
		{"service.version", "/Users/" + userName + "/persona", false},
		{"deployment.environment.name", "production", true},
		{"deployment.environment.name", machine, false},
		{"deployment.environment.name", mailAddr, false},
		{"deployment.environment.name", "my laptop", false},
		{"service.instance.id", "9f86d081884c7d65", true},
		{"service.instance.id", userName, false},
		{"user.email", mailAddr, false},
		{"gen_ai.input.messages", chatEnglish, false},
		{"url.full", "https://" + hostName + "/x", false},
		{"persona.extension.method", "HTTP /models", true}, // what an extension relays (extmgr's httpRoute)
		{"persona.extension.method", "HTTP /", true},
		{"persona.extension.method", "HTTP /Users/" + userName, false},
	}
	for _, c := range strs {
		if got := e.String(c.key, c.value); got != c.ok {
			t.Errorf("String(%q, %q) = %v, want %v", c.key, c.value, got, c.ok)
		}
	}
	if e.Int("service.name") || e.Bool("client.address") || e.Float("unlisted.key") {
		t.Error("a number or a boolean leaves under a key that does not take one")
	}
	var none *Egress
	if none.String("service.name", "persona-hub") {
		t.Error("nil Egress let an attribute through")
	}
}

// Span names leave only when listed or a route template with its method; anything else leaves as Unlisted.
func TestSpanNamesLeaveOnlyAsListed(t *testing.T) {
	e := NewEgress(hostName)
	for name, want := range map[string]string{
		"GET /api/v1/agents/{id}":            "GET /api/v1/agents/{id}",
		"POST /api/v1/agents/{id}/{rest...}": "POST /api/v1/agents/{id}/{rest...}",
		"GET /api/v1/agents/123":             Unlisted, // an id, not a template
		"GET /api/v1/agents/s3f9a2":          Unlisted,
		"GET /api/v1/machines/" + machine:    Unlisted,
		"GET /Users/x":                       Unlisted,
		"/api/v1/agents/{id}":                Unlisted, // no method
		"BREW /api/v1/agents/{id}":           Unlisted,
		"chat with Grace about the trip":     Unlisted,
		"":                                   Unlisted,
	} {
		if got := e.SpanName(name); got != want {
			t.Errorf("SpanName(%q) = %q, want %q", name, got, want)
		}
	}
	var none *Egress
	if got := none.SpanName("GET /api/v1/agents/{id}"); got != Unlisted {
		t.Errorf("nil Egress let span name %q through", got)
	}
}

// A computer the name list does not have is still hidden by its brackets, rather too much than a name; a request line's
// id, a process tag, errreport's marker, a number, an error code and a placeholder stay. A one-time setup code never
// leaves.
func TestTextHidesBracketedNamesAndCodes(t *testing.T) {
	e := NewEgress(hostName, userName)
	for _, tc := range []struct{ in, gone, kept string }{
		{"relay: [acme-design-mbp] connection lost", "acme-design-mbp", "relay: [<machine>] connection lost"},
		{"relay: peers [studio-west tower-b] up", "studio-west", "relay: peers [<machine>] up"},
		{"[DESKTOP-AB12CD] relay up", "DESKTOP-AB12CD", "[<machine>] relay up"},
		{"node: [deadbeef] relay up", "deadbeef", "[<machine>] relay up"},
		{"[bc110a64] GET /api/v1/x -> 503 (4ms)", "", "[bc110a64] GET "},
		{"[slot a] ready", "", "[slot a] ready"},
		{"[reported] handler panic", "", "[reported] handler panic"},
		{"upstream [502] again", "", "[502]"},
		{"reply [not_found], [HTTP_502], [ENOENT]", "", "[not_found], [HTTP_502], [ENOENT]"},
		{"devices: [<machine>] rpc call", "", "[<machine>] rpc call"},
		{"admin: setup code AB12-CD34 is valid for 10 minutes", "AB12-CD34", "setup code <redacted>"},
		{"admin: a new setup code was printed", "", "setup code was printed"},
	} {
		got := e.Text(tc.in)
		if tc.gone != "" && strings.Contains(got, tc.gone) {
			t.Errorf("Text(%q) = %q, which still has %q", tc.in, got, tc.gone)
		}
		if !strings.Contains(got, tc.kept) {
			t.Errorf("Text(%q) = %q, want it to keep %q", tc.in, got, tc.kept)
		}
	}
}
