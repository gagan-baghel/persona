package nodekit

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/testkit"
)

func TestScrolledUp(t *testing.T) {
	for screen, want := range map[string]string{
		"✻ Brewed for 7s                Jump to bottom (ctrl+End) ↓": "ctrl+end",
		"✻ Brewed for 7s                Jump to bottom (click) ↓":    "ctrl+end",
		"✻ Brewed for 7s     Jump to bottom: fn+↓ to scroll":         "ctrl+end",
		"✻ Brewed for 7s     3 new messages (ctrl+End) ↓":            "ctrl+end",
		"✻ Brewed for 7s     Jump to bottom (ctrl+g) ↓":              "ctrl+g", // a rebound scroll:bottom
	} {
		if keys, ok := ScrolledUp(screen); !ok || strings.Join(keys, " ") != want {
			t.Errorf("%q: %q %v, want %q", screen, keys, ok, want)
		}
	}
	for _, screen := range []string{testkit.ClaudeIdleScreen, testkit.ClaudeQueuedScreenCtrlEnter, "● Scroll down to jump to bottom."} {
		if keys, ok := ScrolledUp(screen); ok {
			t.Errorf("not scrolled up: %q gave %q", screen, keys)
		}
	}
}

func TestSendNowOffer(t *testing.T) {
	for screen, want := range map[string]string{
		testkit.ClaudeQueuedScreen:               "ctrl+x ctrl+s",
		testkit.ClaudeQueuedScreenCtrlEnter:      "ctrl+enter",
		"❯ x\n   ctrl+x   ctrl+s  to send   now": "ctrl+x ctrl+s", // spacing as the terminal lays it out
		"❯ x\n  ctrl+enter\n  to send now":       "ctrl+enter",
		// the same keys, worded or cased otherwise
		"❯ x\n  Ctrl+Enter to send now":                 "ctrl+enter",
		"❯ x\n  (ctrl+enter to send now)":               "ctrl+enter",
		"❯ x\n  ctrl+enter · send now":                  "ctrl+enter",
		"❯ x\n  ctrl+enter: send now":                   "ctrl+enter",
		"❯ x\n  ctrl+enter send now":                    "ctrl+enter",
		"❯ x\n  ⌃⏎ to send now":                         "ctrl+enter",
		"❯ x\n  ^X ^S to send now":                      "ctrl+x ctrl+s",
		"❯ x\n  opt+enter to send now":                  "alt+enter",
		"❯ x\n  ctrl+shift+s to send now":               "ctrl+shift+s",
		"❯ x\n  ctrl+enter to send now · esc to cancel": "ctrl+enter",
		// the message ends in key names: only the hint's own keys
		"❯ stop it with ctrl+c   ctrl+enter to send now":  "ctrl+enter",
		"❯ stop it with ctrl+c\n  ctrl+enter to send now": "ctrl+enter",
		// output above quotes an older hint: the lowest is the one beside the queue
		"  ⎿  ctrl+x ctrl+s to send now\n❯ x\n  ctrl+enter to send now": "ctrl+enter",
		// a label before the keys (2.1.326), whatever it says or binds
		testkit.ClaudeQueuedScreenQueuedLabel:                    "ctrl+enter",
		"❯ x\n  ⎿  Queued · ctrl+x ctrl+s to send now":           "ctrl+x ctrl+s",
		"❯ x\n  ⎿  Queued · Ctrl+Enter to send now":              "ctrl+enter",
		"❯ x\n  ⎿  Queued • ctrl+enter to send now":              "ctrl+enter",
		"❯ x\n  ⎿  Waiting · ⌃⏎ to send now":                     "ctrl+enter",
		"❯ x\n∷ Queued · ctrl+enter to send now":                 "ctrl+enter",
		"❯ x\n  ⎿  Queued · ctrl+enter to send now  ":            "ctrl+enter",
		"❯ fix the ctrl+c\n  ⎿  Queued · ctrl+enter to send now": "ctrl+enter",
		// Antigravity CLI (agy) queued line hint
		"Check the tests... (alt+m to send immediately)":   "alt+m",
		"❯ Check the tests... (Alt+M to send immediately)": "alt+m",
		"Fix foo(bar) (opt+m to send immediately)":         "alt+m",
		"  (alt+m to send immediately)":                    "alt+m",
		"Check the tests... (alt+m to send immediately)  ": "alt+m",
	} {
		if _, keys := SendNowOffer(screen); strings.Join(keys, " ") != want {
			t.Errorf("keys %q, want %q in\n%s", keys, want, screen)
		}
	}
	for screen, want := range map[string]string{
		testkit.ClaudeQueuedScreenOtherKeys:        "cmd+enter to send now",
		"❯ x\n  click to send now":                 "click to send now",
		"❯ x\n  fn+enter to send now":              "fn+enter to send now",
		"❯ x\n  ctrl+x cmd+s to send now":          "ctrl+x cmd+s to send now",
		"❯ x\n  ⎿  Queued · click to send now":     "click to send now",
		"❯ x\n  ⎿  Queued · cmd+enter to send now": "cmd+enter to send now",
	} {
		if hint, keys := SendNowOffer(screen); hint != want || keys != nil {
			t.Errorf("unpressable: %q %q, want %q and no keys", hint, keys, want)
		}
	}
	for _, screen := range []string{testkit.ClaudeIdleScreen, testkit.ClaudeQueuedScreenNoHint, "⏺ I am going to send now.",
		"● Press ctrl+enter to send now", "● Use ctrl+enter to send now.", "❯ x\n  to send now", "❯ x\n  the end to send now",
		// a label with no keys after it, or words between the separator and the keys
		"❯ x\n  ⎿  Queued · to send now", "● Done · press ctrl+enter to send now"} {
		if hint, keys := SendNowOffer(screen); hint != "" || keys != nil {
			t.Errorf("no hint in %q: %q %q", screen, hint, keys)
		}
	}
	if !OffersSendNow(testkit.ClaudeQueuedScreen) || !OffersSendNow(testkit.ClaudeQueuedScreenCtrlEnter) || !OffersSendNow(testkit.ClaudeQueuedScreenQueuedLabel) ||
		OffersSendNow(testkit.ClaudeIdleScreen) || OffersSendNow(testkit.ClaudeQueuedScreenOtherKeys) {
		t.Fatal("the hint is what tells a queued message Persona can send")
	}
}

func TestParseAgyQueuedLines(t *testing.T) {
	screen := strings.Join([]string{
		"  Running unit tests...",
		"I need (something to send immediately) in prose",
		"Also run the linter... (alt+m to send immediately)",
		"❯ And check git diff (Alt+M to send immediately)",
		"• Fix foo(bar) (opt+m to send immediately)",
		"  ▸ Check the screenshot... (alt+m to send immediately)",
		"▹ Review the logs... (alt+m to send immediately)",
		"▶ Update the notes... (alt+m to send immediately)",
		"‣ Compare ▸ and ▹... (alt+m to send immediately)",
		"────────────────────────────────────────",
	}, "\n")
	want := []string{
		"Also run the linter...",
		"And check git diff",
		"Fix foo(bar)",
		"Check the screenshot...",
		"Review the logs...",
		"Update the notes...",
		"Compare ▸ and ▹...",
	}
	if got := ParseAgyQueuedLines(screen); !slices.Equal(got, want) {
		t.Fatalf("ParseAgyQueuedLines() = %q, want %q", got, want)
	}
	if got := ParseAgyQueuedLines(testkit.ClaudeIdleScreen); len(got) != 0 {
		t.Fatalf("idle screen parsed queued lines %q, want none", got)
	}
}
