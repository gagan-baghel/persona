package screen

import (
	"strings"
	"testing"
)

// Claude Code's usage-limit question counts only with stop and wait selected; any other screen does not (#21797).
func TestLimitQuestionStopSelected(t *testing.T) {
	q := fixture(t, "claude-limit-question.txt")
	if !LimitQuestionStopSelected(q) {
		t.Fatal("the question with stop and wait selected")
	}
	if !LimitQuestionStopSelected("\x1b[36m   ❯ 1. Stop and wait for limit to reset\x1b[0m\n     3. Switch to usage credits") {
		t.Error("the question drawn in color")
	}
	wait := strings.Replace(strings.Replace(q, "❯ 1.", "  1.", 1), "  2. Wait here", "❯ 2. Wait here", 1)
	if LimitQuestionStopSelected(wait) {
		t.Error("with the wait in the terminal selected")
	}
	credits := strings.Replace(strings.Replace(q, "❯ 1.", "  1.", 1), "  3. Switch", "❯ 3. Switch", 1)
	if LimitQuestionStopSelected(credits) {
		t.Error("with the usage credits selected")
	}
	// The choice quoted above another dialog: the cursor is on that dialog.
	other := q + "\n" + fixture(t, "claude-2.1.312-trust-162.txt")
	if LimitQuestionStopSelected(other) {
		t.Error("another dialog under the quoted question")
	}
	for _, name := range []string{"claude-2.1.312-empty-162.txt", "claude-2.1.312-trust-162.txt", "claude-2.1.312-model-picker-162.txt",
		"claude-2.1.316-danger-rm-120.txt"} {
		if LimitQuestionStopSelected(fixture(t, name)) {
			t.Errorf("%s", name)
		}
	}
}

// Claude Code's usage-limit wait that goes on by itself: the status under the input box once the wait choice was
// taken (weekly and 5-hour limits), and at the reset ("Continuing shortly"). Nothing on it asks for an answer.
func TestLimitAutoContinue(t *testing.T) {
	for _, name := range []string{"claude-limit-auto-continue-56.txt", "claude-limit-continuing-shortly-56.txt"} {
		s := fixture(t, name)
		if !LimitAutoContinue(s) {
			t.Errorf("%s: not read as the usage-limit wait", name)
		}
		if d := ParseDialog(s); d != nil {
			t.Errorf("%s: read as a dialog %+v", name, d)
		}
		if LimitQuestionStopSelected(s) {
			t.Errorf("%s: read as the limit question", name)
		}
	}
	// A narrow pane wraps the status; drawn in color it is the same.
	wrapped := strings.Replace(fixture(t, "claude-limit-auto-continue-56.txt"), "Continuing automatically at 3am · esc to cancel",
		"Continuing automatically at\n    3am · esc to cancel", 1)
	if !LimitAutoContinue(wrapped) || !LimitAutoContinue("\x1b[33m"+wrapped+"\x1b[0m") {
		t.Error("the status wrapped or in color")
	}
	// Not: the question itself (it waits for a choice), the words quoted in the conversation, other screens.
	for _, name := range []string{"claude-limit-question.txt", "claude-limit-reached-quoted-56.txt", "claude-2.1.312-empty-162.txt",
		"claude-2.1.312-trust-162.txt", "claude-2.1.316-danger-rm-120.txt", "claude-2.1.322-bypass-confirm-160.txt"} {
		if LimitAutoContinue(fixture(t, name)) {
			t.Errorf("%s: read as the usage-limit wait", name)
		}
	}
	// Only the wait is: a limit reached with no automatic continuation still waits on someone.
	stopped := strings.Replace(fixture(t, "claude-limit-continuing-shortly-56.txt"), "Continuing shortly · esc to cancel", "/usage-credits to continue now", 1)
	if LimitAutoContinue(stopped) {
		t.Error("a limit with no automatic continuation")
	}
}

// The usage-limit question's choices: only "Switch to usage credits" spends; the question is told by its stop choice.
func TestLimitQuestionSpends(t *testing.T) {
	d := ParseDialog(fixture(t, "claude-limit-question.txt"))
	if d == nil || !LimitQuestion(d) || d.Question != "What do you want to do?" || len(d.Options) != 3 {
		t.Fatalf("the limit question: %+v", d)
	}
	for i, want := range []bool{false, false, true} {
		if got := LimitQuestionSpends(d, d.Options[i]); got != want {
			t.Errorf("option %d %q spends = %v", i+1, d.Options[i].Label, got)
		}
	}
	trust := ParseDialog(fixture(t, "claude-2.1.312-trust-162.txt"))
	if LimitQuestion(trust) || LimitQuestion(nil) {
		t.Error("another dialog taken for the limit question")
	}
	for _, o := range trust.Options {
		if LimitQuestionSpends(trust, o) {
			t.Errorf("trust option %q spends", o.Label)
		}
	}
}
