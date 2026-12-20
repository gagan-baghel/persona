package node

import (
	"context"
	"fmt"
	"github.com/nwverse/persona/server/internal/agentexec/modelpool"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/orcart/orcarttest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

// Permission mode, effort, speed and model changes on an Orca terminal (#17042), against the fake runtime. The screens
// are what Orca's terminal.read gave for Claude Code 2.1.331 on an isolated runtime (1.4.277, and 1.4.284 for the box
// probe): the box's prompt row comes back as its bare ❯ and the box's text as the read's draft, the same for a typed
// draft and for Claude's grey suggestion. Text in the box is probed before a command goes in (boxprobe.go): Claude's
// suggestion gives way to a typed key, a draft keeps its text.

var orcaRule = strings.Repeat("─", 120)

// orcaClaudeScreen is a resting Claude Code 2.1.331 on Orca 1.4.277: its last turn, the box (its prompt row as Orca
// leaves it, the bare ❯) and the footer.
func orcaClaudeScreen(footer string) string {
	return " ▐▛███▛█   Claude Code v2.1.331\n▝▜██████▀  Opus 5.5 · API Usage Billing\n ▝▝   ▝▝   /work/repo\n" +
		"❯ again\n● Hello there, all done.\n✻ Churned for 0s · done 9:16 AM\n" + orcaRule + "\n❯\n" + orcaRule + "\n" + footer + "\n"
}

const (
	orcaManualFooter = "  ⏸ manual mode on · ? for shortcuts"
	orcaEffortPicker = "❯ /effort\n" + "────────────────────────────────────────\n" + "  Effort\n" +
		"                             Faster                             Smarter\n" +
		"                             ──────────▲───────────────────────────────      Ultracode  off\n" +
		"                             low     medium     high     xhigh      max      Tab to toggle\n" +
		"  ←/→ to adjust · s to use this session only · Enter to save · Esc to cancel\n"
	orcaEffortDone = "❯ /effort\n  ⎿  Set effort level to medium (this session only): Balanced approach with standard implementation and testing\n"
)

// orcaWritten is what went into term_1 so far, one string per write.
func orcaWritten(o *orcarttest.Fake) []string {
	var out []string
	for _, w := range o.Writes() {
		if w.Handle == "term_1" && !w.Close {
			out = append(out, w.Text)
		}
	}
	return out
}

// orcaRead answers terminal.read with text and Orca's draft.
func orcaRead(text, draft string) map[string]any {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	t := map[string]any{"handle": "term_1", "status": "running", "source": "screen", "tail": lines}
	if draft != "" {
		t["draft"] = draft
	}
	return map[string]any{"terminal": t}
}

// orcaBoxShown is what Claude's box shows after the writes, as Claude Code 2.1.331 takes them (checked live on Orca
// 1.4.284, #17042): suggestion shows (grey) while nothing is typed; a key or a paste goes in after the typed text;
// a backspace (DEL) deletes its last character; ctrl+k at the end changes nothing and ctrl+u deletes the last row
// (#19340); a carriage return submits the box and empties it, the suggestion gone.
func orcaBoxShown(writes []string, suggestion, typed string) string {
	for _, w := range writes {
		switch {
		case w == "\x7f":
			if r := []rune(typed); len(r) > 0 {
				typed = string(r[:len(r)-1])
			}
		case w == "\x0b":
		case w == "\x15":
			typed = typed[:strings.LastIndex(typed, "\n")+1]
		case w == "\r":
			typed, suggestion = "", ""
		case strings.HasPrefix(w, pasteStart):
			typed += strings.TrimSuffix(strings.TrimPrefix(w, pasteStart), pasteEnd)
		case strings.HasPrefix(w, "\x1b") || w == "\t":
		default:
			typed += w
		}
	}
	if typed == "" {
		return suggestion
	}
	return strings.TrimSpace(typed)
}

// orcaBoxReads answers terminal.read with Claude's box after what went into term_1 so far (orcaBoxShown), over a
// resting Claude Code; after then answers once its result is non-empty (the screen a command left).
func orcaBoxReads(o *orcarttest.Fake, suggestion, typed string, after func(writes []string) string) {
	o.Handle("terminal.read", func(map[string]any) any {
		w := orcaWritten(o)
		if after != nil {
			if s := after(w); s != "" {
				return orcaRead(s, "")
			}
		}
		return orcaRead(orcaClaudeScreen(orcaManualFooter), orcaBoxShown(w, suggestion, typed))
	})
}

// orcaEffortScreens answers terminal.read like Claude Code: the box (orcaBoxShown) until /effort and Enter went in,
// the picker until the session-only key, then the result over an empty box.
func orcaEffortScreens(o *orcarttest.Fake, suggestion, typed string) {
	orcaBoxReads(o, suggestion, typed, func(w []string) string {
		opened := -1
		for i := 1; i < len(w); i++ {
			if w[i-1] == "/effort" && w[i] == "\r" {
				opened = i
				break
			}
		}
		switch {
		case opened < 0:
			return ""
		case strings.Contains(strings.Join(w[opened:], "|"), "|s"):
			return orcaEffortDone + orcaRule + "\n❯\n" + orcaRule + "\n" + orcaManualFooter + "\n"
		}
		return orcaEffortPicker
	})
}

// orcaEffortKeys is what an effort change to medium types once the box is free: /effort, Enter, the slider's keys and
// the session-only key.
func orcaEffortKeys() []string {
	want := []string{"/effort", "\r"}
	for _, k := range modelpool.EffortPickerKeys("medium") {
		b, _ := orcaKeyBytes(k)
		want = append(want, b)
	}
	return append(want, "s")
}

// An effort change types /effort into an empty box, moves the slider and confirms for this session only ("s"). Text
// in the box is probed first: Claude's grey suggestion gives way to the sentinel and comes back after its backspace,
// and the change goes on; a typed draft keeps its text, and the change is refused with only the sentinel and its
// backspace typed (once: asked again with the same draft, nothing is typed). A box that ignores the sentinel (vim's
// NORMAL state) cannot be told: refused, the sentinel not erased on a guess. The new-session tip, which Orca leaves
// in the row, is an empty box.
func TestOrcaEffortChange(t *testing.T) {
	fastBoxProbe(t)
	n, o, _ := orcaSession(t)
	orcaEffortScreens(o, "", "")
	if _, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "medium"}); err != nil {
		t.Fatal(err)
	}
	if got, want := orcaWritten(o), orcaEffortKeys(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("typed %q, want %q", got, want)
	}
	if inv := o.Invalid(); len(inv) != 0 {
		t.Errorf("params Orca would refuse: %v", inv)
	}

	// Claude's suggestion: probed, then the change goes on.
	n, o, _ = orcaSession(t)
	orcaEffortScreens(o, "run the tests", "")
	if _, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "medium"}); err != nil {
		t.Fatal(err)
	}
	if got, want := orcaWritten(o), append([]string{"z", "\x7f"}, orcaEffortKeys()...); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("with the suggestion: typed %q, want %q", got, want)
	}
	if inv := o.Invalid(); len(inv) != 0 {
		t.Errorf("params Orca would refuse: %v", inv)
	}

	// A typed draft (also one of two lines, or ending in spaces): refused, the draft as it was.
	for _, draft := range []string{"fix the flaky test", "line one\nline two", "fix the test   "} {
		t.Run(draft, func(t *testing.T) {
			n, o, _ := orcaSession(t)
			orcaEffortScreens(o, "run the tests", draft)
			shown := strings.TrimSpace(draft)
			_, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "high"})
			code, data := refusalOf(t, err)
			if code != screen.InputDraft || data["draft"] != shown || !strings.Contains(err.Error(), i18n.T(i18n.Default, "rpc-errors.effort_input_draft", i18n.Args{"draft": shown})) {
				t.Fatalf("refusal %q %v: %v", code, data, err)
			}
			if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f" || orcaBoxShown(w, "run the tests", draft) != shown {
				t.Fatalf("typed %q into a draft", w)
			}
			// Asked again while the box shows the same draft: refused, nothing typed.
			if _, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "high"}); refusalCode(err) != screen.InputDraft {
				t.Fatalf("again: %v", err)
			}
			if w := orcaWritten(o); len(w) != 2 {
				t.Fatalf("probed the same draft again: %q", w)
			}
		})
	}

	// A box that ignores the sentinel: cannot tell, refused; the sentinel is not erased on a guess.
	n, o, _ = orcaSession(t)
	o.Handle("terminal.read", func(map[string]any) any { return orcaRead(orcaClaudeScreen(orcaManualFooter), "fix it") })
	_, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "high"})
	if code, data := refusalOf(t, err); code != screen.InputDraft || data["draft"] != "fix it" || !strings.Contains(err.Error(), i18n.T(i18n.Default, "rpc-errors.input_box_unclear", i18n.Args{"draft": "fix it"})) {
		t.Fatalf("unclear box: %q %v: %v", code, data, err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z" {
		t.Fatalf("typed %q", w)
	}

	// An Orca older than the draft field draws the box's text in the row: probed the same way.
	n, o, _ = orcaSession(t)
	o.Handle("terminal.read", func(map[string]any) any {
		row := "❯ " + orcaBoxShown(orcaWritten(o), "", "fix the flaky test")
		return orcaRead(strings.Replace(orcaClaudeScreen(orcaManualFooter), "\n❯\n", "\n"+row+"\n", 1), "")
	})
	if _, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "effort": "high"}); refusalCode(err) != screen.InputDraft {
		t.Fatalf("older Orca: %v", err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f" {
		t.Fatalf("older Orca: typed %q", w)
	}
	// Claude's new-session tip stays in the row (Orca knows it is a placeholder): the box is empty, nothing probed.
	n, o, _ = orcaSession(t)
	orcaEffortScreens(o, "", "")
	tip := strings.Replace(orcaClaudeScreen(orcaManualFooter), "\n❯\n", "\n❯ Try \"fix typecheck errors\"\n", 1)
	if b, err := n.claudeBox(context.Background(), "orca:tab1:leaf1", true); err != nil || b.draft || b.text != "" {
		t.Fatalf("empty box: %+v %v", b, err)
	}
	o.Handle("terminal.read", func(map[string]any) any { return orcaRead(tip, "") })
	if b, err := n.claudeBox(context.Background(), "orca:tab1:leaf1", true); err != nil || b.draft {
		t.Fatalf("tip read as a draft: %+v %v", b, err)
	}
	if w := orcaWritten(o); len(w) != 0 {
		t.Fatalf("probed an empty box: %q", w)
	}
}

// A permission-mode change presses shift+tab until the footer shows the mode: no text goes in, so a draft (or Claude's
// suggestion) in the box does not stop it.
func TestOrcaPermissionModeChange(t *testing.T) {
	n, o, _ := orcaSession(t)
	footers := []string{orcaManualFooter, "  ⏵⏵ accept edits on (shift+tab to cycle)", "  ⏸ plan mode on (shift+tab to cycle)",
		"  ⏵⏵ auto mode on (shift+tab to cycle)"}
	o.Handle("terminal.read", func(map[string]any) any {
		presses := 0
		for _, w := range orcaWritten(o) {
			if w == "\x1b[Z" {
				presses++
			}
		}
		return orcaRead(orcaClaudeScreen(footers[presses%len(footers)]), "run the tests")
	})
	if _, err := request(t, n, "session.modes", map[string]any{"session_id": sidA, "permission_mode": "plan"}); err != nil {
		t.Fatal(err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "\x1b[Z|\x1b[Z" {
		t.Fatalf("pressed %q, want shift+tab twice", w)
	}
	if mode, _ := n.modesOf(sidA); mode != "plan" {
		t.Errorf("mode noted %q", mode)
	}
}

// A speed change on an Orca terminal submits /fast through Orca (a paste and a carriage return) and waits for Claude's
// own record of it; text in the box is probed first: Claude's suggestion lets it in, a typed draft refuses it, naming
// the text, with only the probe's sentinel and backspace typed.
func TestOrcaClaudeTerminalSpeed(t *testing.T) {
	fastBoxProbe(t)
	n, _, o, procs, home := orcaNode(t)
	path := writeTranscript(t, home, orcaCwd, sidA, time.Now(), `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","version":"2.1.331","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"Done"}],"usage":{"speed":"standard"}}}`)
	writeClaudePID(t, home, 4242, sidA)
	o.SetTerminals(orcaTerm("term_1", "tab1", "leaf1", "claude"))
	o.SetWorktrees(orcarttest.Worktree("repo::"+orcaCwd, orcaCwd, "refs/heads/feature-x",
		orcarttest.Agent("tab1:leaf1", "claude", "done")))
	procs.set("tab1:leaf1", orcaProc{pid: 4242, agent: "claude"})
	o.SetBoxScreen("term_1", orcaClaudeScreen(orcaManualFooter), "")
	row := byID(listSessions(t, n))[sidA]
	if row.PaneID != "orca:tab1:leaf1" || row.ServiceTier != "default" || strings.Join(speedIDs(row.ServiceTiers), ",") != "default,priority" {
		t.Fatalf("Orca row speeds: %q %q %v", row.PaneID, row.ServiceTier, row.ServiceTiers)
	}
	o.Handle("terminal.send", func(p map[string]any) any {
		w := orcaWritten(o)
		if len(w) >= 2 && w[len(w)-1] == "\r" && strings.Contains(w[len(w)-2], "/fast ") {
			out := "Fast mode ON · $8/$40 per Mtok"
			if strings.Contains(w[len(w)-2], "/fast off") {
				out = "Fast mode OFF"
			}
			appendLine(t, path, fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"<local-command-stdout>%s</local-command-stdout>"}}`,
				time.Now().UTC().Format(time.RFC3339Nano), out))
		}
		return map[string]any{"send": map[string]any{"handle": "term_1", "accepted": true, "bytesWritten": 1}}
	})
	o.Reset()
	if err := n.setSessionSpeed(context.Background(), sidA, "priority"); err != nil {
		t.Fatal(err)
	}
	if w := orcaWritten(o); len(w) != 2 || w[0] != pasteStart+"/fast on"+pasteEnd || w[1] != "\r" {
		t.Fatalf("typed %q", w)
	}
	if row := byID(listSessions(t, n))[sidA]; row.ServiceTier != "priority" {
		t.Fatalf("speed shown %q", row.ServiceTier)
	}

	// Claude's suggestion in the box: probed, then /fast goes in.
	orcaBoxReads(o, "run the tests", "", nil)
	o.Reset()
	if err := n.setSessionSpeed(context.Background(), sidA, "default"); err != nil {
		t.Fatalf("speed with Claude's suggestion: %v", err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f|"+pasteStart+"/fast off"+pasteEnd+"|\r" {
		t.Fatalf("with the suggestion: typed %q", w)
	}

	// A typed draft: refused, naming it, the draft as it was.
	orcaBoxReads(o, "run the tests", "fix the flaky test", nil)
	o.Reset()
	err := n.setSessionSpeed(context.Background(), sidA, "default")
	if code, data := refusalOf(t, err); code != screen.InputDraft || data["draft"] != "fix the flaky test" {
		t.Fatalf("speed with a draft in the box: %q %v", code, data)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f" {
		t.Fatalf("typed %q into a draft", w)
	}
	if inv := o.Invalid(); len(inv) != 0 {
		t.Errorf("params Orca would refuse: %v", inv)
	}
}

// A model change on an Orca terminal pastes /model <id> once the box is free: Claude's suggestion is probed away, a
// typed draft refuses it (before the probe, the command went into the draft and both were submitted).
func TestOrcaModelSwitchProbesTheBox(t *testing.T) {
	fastBoxProbe(t)
	modelSet := func(w []string) string {
		if len(w) >= 2 && w[len(w)-1] == "\r" && strings.Contains(w[len(w)-2], "/model opus") {
			return orcaClaudeScreen(orcaManualFooter) + "❯ /model opus\n  ⎿  Set model to Opus 4.1 (claude-opus-4-1)\n"
		}
		return ""
	}
	n, o, _ := orcaSession(t)
	orcaBoxReads(o, "run the tests", "", modelSet)
	if err := setModel(t, n, sidA, "opus"); err != nil {
		t.Fatal(err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f|"+pasteStart+"/model opus"+pasteEnd+"|\r" {
		t.Fatalf("typed %q", w)
	}
	if inv := o.Invalid(); len(inv) != 0 {
		t.Errorf("params Orca would refuse: %v", inv)
	}

	n, o, _ = orcaSession(t)
	orcaBoxReads(o, "run the tests", "fix the flaky test", modelSet)
	err := setModel(t, n, sidA, "opus")
	if code, data := refusalOf(t, err); code != screen.InputDraft || data["draft"] != "fix the flaky test" {
		t.Fatalf("model with a draft in the box: %q %v: %v", code, data, err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f" {
		t.Fatalf("typed %q into a draft", w)
	}
}

// A queued ultracode switch checks the box the same way before it types /effort ultracode.
func TestOrcaUltracodeBoxClear(t *testing.T) {
	fastBoxProbe(t)
	n, o, _ := orcaSession(t)
	orcaBoxReads(o, "run the tests", "", nil)
	if err := n.ultracodeBoxClear(context.Background(), "orca:tab1:leaf1"); err != nil {
		t.Fatalf("with Claude's suggestion: %v", err)
	}
	orcaBoxReads(o, "run the tests", "fix the flaky test", nil)
	o.Reset()
	if err := n.ultracodeBoxClear(context.Background(), "orca:tab1:leaf1"); refusalCode(err) != screen.InputDraft {
		t.Fatalf("with a draft: %v", err)
	}
	if w := orcaWritten(o); strings.Join(w, "|") != "z|\x7f" {
		t.Fatalf("typed %q", w)
	}
}

// #2553 on Orca: a dialog Orca does not report (it calls the agent done) holds a resting Claude; the node reads its
// plain screen and lists it as needing the user, the dialog's first line its reason, and done again once it is gone.
func TestOrcaDialogOnARestingClaudeNeedsYou(t *testing.T) {
	old := paneDialogEvery
	paneDialogEvery = 0
	t.Cleanup(func() { paneDialogEvery = old })
	n, o, _ := orcaSession(t)
	o.SetScreen("term_1", screenFixture(t, "claude-2.1.309-auto-mode-notice-120.txt"))
	waitRow := func(status string) proto.Session {
		t.Helper()
		var s proto.Session
		waitFor(t, "the row "+status, func() bool { s = paneRow(t, n, sidA); return s.Status == status })
		return s
	}
	s := waitRow(proto.StatusBlocked)
	if want := "We're changing auto mode to no longer charge for classifier requests in Claude Code."; s.AttentionReason != want {
		t.Fatalf("reason %q", s.AttentionReason)
	}
	o.SetBoxScreen("term_1", orcaClaudeScreen(orcaManualFooter), "")
	if s := waitRow(proto.StatusDone); s.AttentionReason != "" {
		t.Fatalf("reason left %q", s.AttentionReason)
	}
}
