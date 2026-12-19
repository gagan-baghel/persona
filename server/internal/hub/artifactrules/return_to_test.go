package artifactrules

import (
	"strings"
	"testing"
)

func TestReturnTo(t *testing.T) {
	const token = "token123"
	home := "/s/token123/"
	cases := map[string]string{
		"":                                 home,
		"notes.html":                       home, // not under the full home prefix
		home + "notes.html?tab=2":          home + "notes.html?tab=2",
		home + "a/../../x":                 home,
		home + "docs/./x":                  home,
		home + "__persona/logout":          home,
		home + "__state/mine/item?key=x":   home,
		"/s/" + token + "//evil":           home,
		"https://evil.example.com/":        home,
		"https://pages.example.com" + home: home,
		"//evil.example.com" + home:        home,
		"/other/path":                      home,
	}
	for raw, want := range cases {
		if got := ReturnTo(raw, token); got != want {
			t.Errorf("ReturnTo(%q) = %q, want %q", raw, got, want)
		}
	}

	// Oversized input falls back to home.
	if got := ReturnTo(home+strings.Repeat("a", 3000), token); got != home {
		t.Errorf("oversized return_to = %q, want home", got)
	}

	// Control characters are rejected.
	if got := ReturnTo(home+"a\nb", token); got != home {
		t.Errorf("control-char return_to = %q, want home", got)
	}

	// A query and escaped path are preserved.
	if got := ReturnTo(home+"a%20b.html?x=1&y=2", token); got != home+"a%20b.html?x=1&y=2" {
		t.Errorf("escaped return_to = %q", got)
	}
}
