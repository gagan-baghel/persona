package tuisubmit

import (
	"context"
	"strings"
	"testing"
	"time"
)

// withConfig overrides the timing config for the Submit-level wiring tests.
func withConfig(c config) Option {
	return func(o *options) { o.cfg = &c }
}

// submitPane is the minimal Pane the Submit entry point drives.
type submitPane struct {
	pastes int
	enters int
}

func (p *submitPane) SendText(context.Context, string, string) error {
	p.pastes++
	return nil
}

func (p *submitPane) Keys(context.Context, string, ...string) error {
	p.enters++
	return nil
}

// typedCompactScreen is the freshly pasted /compact draft; emptyScreen is the
// box after Enter accepted the command. Both are plain screens without colors,
// which screen.ClaudeInput still classifies as a draft / empty box.
const typedCompactScreen = "────────────\n❯ /compact focus on auth tests\n────────────\n"
const emptyBoxScreen = "────────────\n❯\n────────────\n"

// TestSubmitCompactAcceptsEmptyBoxWithoutTranscript proves the production
// wiring detects /compact from the pasted text and accepts the emptied box
// even though the anchored transcript is known but never contains the row.
func TestSubmitCompactAcceptsEmptyBoxWithoutTranscript(t *testing.T) {
	pane := &submitPane{}
	reads := 0
	read := func(context.Context) (string, string, error) {
		reads++
		if reads == 1 {
			return typedCompactScreen, typedCompactScreen, nil
		}
		return emptyBoxScreen, emptyBoxScreen, nil
	}
	cfg := fastConfig()
	err := Submit(context.Background(), pane, "pane-0", "/compact focus on auth tests",
		WithStrict(true),
		WithRead(read),
		WithAnchor(func() (string, int64) { return "/nonexistent/compact-submit.jsonl", 0 }),
		WithOwn(func(box string) bool { return strings.Contains(box, "/compact") }),
		withConfig(cfg),
	)
	if err != nil {
		t.Fatalf("/compact must be confirmed by the empty box, got %v", err)
	}
	if pane.pastes != 1 || pane.enters != 1 {
		t.Fatalf("want one paste and one Enter, got paste=%d enter=%d", pane.pastes, pane.enters)
	}
}

// TestSubmitOrdinaryPromptStillRequiresTranscriptRow is the wiring-level
// counterpart: the same empty box and missing transcript row must fail for an
// ordinary prompt, so the compact classification is text-specific.
func TestSubmitOrdinaryPromptStillRequiresTranscriptRow(t *testing.T) {
	pane := &submitPane{}
	reads := 0
	read := func(context.Context) (string, string, error) {
		reads++
		if reads == 1 {
			return "────────────\n❯ fix the flaky test\n────────────\n",
				"────────────\n❯ fix the flaky test\n────────────\n", nil
		}
		return emptyBoxScreen, emptyBoxScreen, nil
	}
	cfg := fastConfig()
	cfg.transcriptGrace = 5 * time.Millisecond
	err := Submit(context.Background(), pane, "pane-0", "fix the flaky test",
		WithStrict(true),
		WithRead(read),
		WithAnchor(func() (string, int64) { return "/nonexistent/ordinary-submit.jsonl", 0 }),
		WithOwn(func(box string) bool { return strings.Contains(box, "flaky") }),
		withConfig(cfg),
	)
	if err == nil {
		t.Fatal("ordinary prompt without a transcript row must still fail confirmation")
	}
	if pane.enters != 1 {
		t.Fatalf("ordinary mismatch must not re-Enter, got %d", pane.enters)
	}
}
