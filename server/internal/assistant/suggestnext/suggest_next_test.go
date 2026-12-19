package suggestnext

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The suggestion's own rules, on no Host: what the model reads, how its answer is cleaned, and how a session row shows
// a suggestion. The root's suggest_next_test.go runs the rest through the whole Service.

// pushRisky stands in for the root's risky words (agents_work_turns.go), which the work agents share.
func pushRisky(t string) bool { return strings.Contains(strings.ToLower(t), "push") }

func codexSession() proto.Session {
	return proto.Session{SessionID: "cx1", Agent: "codex", PaneID: "p1", Cwd: "/home/u/src/app"}
}

func TestSuggestionTurnsCap(t *testing.T) {
	var items []proto.Item
	for i := range 12 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		items = append(items, proto.Item{Seq: i + 1, Role: role, Kind: proto.KindText, Text: strings.Repeat("x", 2000)})
	}
	items = append(items, proto.Item{Role: "user", Kind: proto.KindText, Text: "injected", Injected: &proto.Injected{Kind: proto.InjectedFollowup}},
		proto.Item{Role: "user", Kind: proto.KindText, Text: "a picture", Image: &proto.Image{}})
	got := suggestionTurns(items)
	if len(got) > suggestMaxMessages {
		t.Fatalf("%d messages", len(got))
	}
	total := 0
	for _, m := range got {
		total += len([]rune(m.Text))
		if m.Text == "injected" || m.Text == "a picture" {
			t.Fatalf("read %q", m.Text)
		}
	}
	if total > suggestMaxChars {
		t.Fatalf("%d characters", total)
	}
	if got[len(got)-1].Role != "assistant" { // oldest first: the newest visible message last
		t.Fatalf("order: %+v", got[len(got)-1].Role)
	}
}

func TestCleanSuggestion(t *testing.T) {
	for in, want := range map[string]string{
		"  Fix both  ": "Fix both",
		`"Fix both"`:   "Fix both",
		"「继续」":         "继续",
		"NONE":         "",
		"none.":        "",
		"a\nb":         "",
		"":             "",
		"`ls`":         "ls",
		"Do 1 and 3":   "Do 1 and 3",
	} {
		if got := cleanSuggestion(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A risky suggestion of Claude Code's own is marked too.
func TestDecorateSuggestionMarksRisky(t *testing.T) {
	sess := proto.Session{SessionID: "cl1", Agent: "claude", PaneID: "p1", Suggestion: "push to main"}
	Decorate(&sess, nil, pushRisky)
	if !sess.SuggestionRisky {
		t.Fatal("not risky")
	}
	cx := codexSession()
	cx.Status = proto.StatusWorking
	Decorate(&cx, map[string]Reply{"cx1": {text: "Fix both"}}, pushRisky)
	if cx.Suggestion != "" {
		t.Fatal("suggested while working")
	}
	cx.Status = proto.StatusDone
	Decorate(&cx, map[string]Reply{"cx1": {text: "Fix both"}}, pushRisky)
	if cx.Suggestion != "Fix both" || cx.SuggestionRisky {
		t.Fatalf("%q %v", cx.Suggestion, cx.SuggestionRisky)
	}
}
