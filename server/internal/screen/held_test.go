package screen

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// Claude Code's held-message dialog (#25941) reads as its two choices only, with the arrow keys from where the
// cursor is, why it was held, who sent it and the message as shown. The fixtures are assembled from the 2.1.337
// bundle's strings and its layout (testdata/README.md) until a real capture replaces them.
func TestHeldMessageDialog(t *testing.T) {
	for _, tc := range []struct {
		file          string
		deny, deliver []string
		cursor        string
	}{
		{"claude-2.1.337-held-message-120.txt", []string{"enter"}, []string{"down", "enter"}, "1"},
		{"claude-2.1.337-held-message-cursor-deliver-120.txt", []string{"up", "enter"}, []string{"enter"}, "2"},
	} {
		raw, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		d := ParseDialog(string(raw))
		if d == nil || d.Held == nil {
			t.Fatalf("%s: not read as a held message: %+v", tc.file, d)
		}
		if len(d.Options) != 2 || d.Options[0].Label != heldDeny || d.Options[1].Label != heldDeliver ||
			!slices.Equal(d.Options[0].Keys, tc.deny) || !slices.Equal(d.Options[1].Keys, tc.deliver) || d.Cursor != tc.cursor {
			t.Errorf("%s: options %+v cursor %q", tc.file, d.Options, d.Cursor)
		}
		if d.Held.Cause != dialogwire.HeldNoMode || d.Held.Deny != "1" || d.Held.Deliver != "2" {
			t.Errorf("%s: held %+v", tc.file, d.Held)
		}
		if !strings.HasPrefix(d.Question, "Another Claude session sent a message: from an unidentified session") ||
			!strings.Contains(d.Detail, "Pause the database migration") || strings.Contains(d.Detail, "always deliver") {
			t.Errorf("%s: question %q detail %q", tc.file, d.Question, d.Detail)
		}
		if !HeldDialog(string(raw)) || d.Rev == "" {
			t.Errorf("%s: HeldDialog false or no Rev", tc.file)
		}
	}
}

// What can make a key land on the wrong choice gives no keys at all: a cursor on an always-deliver row, Deny and
// Deliver on rows that are not adjacent. Another message held next is another revision, and a screen with no held
// dialog is not one.
func TestHeldMessageDialogSafety(t *testing.T) {
	raw, _ := os.ReadFile("testdata/claude-2.1.337-held-message-120.txt")
	base := string(raw)
	scope := strings.Replace(strings.Replace(base, " ❯ Deny", "   Deny", 1), "   Deliver this message to Claude",
		"   Deliver this message to Claude\n ❯ Always deliver in this session", 1)
	split := strings.Replace(base, "   Deliver this message to Claude", "\n   Deliver this message to Claude", 1)
	for name, text := range map[string]string{"cursor on another choice": scope, "not adjacent": split} {
		d := ParseDialog(text)
		if d == nil || d.Held == nil || d.Held.Deliver != "" || d.Held.Deny != "" || len(d.Options[0].Keys)+len(d.Options[1].Keys) != 0 {
			t.Errorf("%s: %+v", name, d)
		}
	}
	other := ParseDialog(strings.Replace(base, "Pause the database migration", "Drop the staging database", 1))
	if first := ParseDialog(base); other == nil || first == nil || other.Rev == first.Rev {
		t.Error("another held message has the same revision")
	}
	if HeldDialog(strings.Replace(base, heldTitle, "Some other dialog", 1)) {
		t.Error("a dialog without the title read as a held message")
	}
}
