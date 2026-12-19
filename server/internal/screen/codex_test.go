package screen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each recorded Codex screen, colored and plain, reads as the view it is.
func TestReadCodexFixtures(t *testing.T) {
	for _, c := range []struct {
		name, view, draft string
	}{
		{"codex-0.153.4-empty-120", CodexComposer, ""},
		{"codex-0.163.0-empty-120", CodexComposer, ""},
		{"codex-0.174.0-empty-120", CodexComposer, ""},
		{"codex-0.153.4-draft-120", CodexComposer, "half typed draft"},
		{"codex-0.174.0-draft-120", CodexComposer, "check the build"},
		{"codex-0.153.4-slash-popup-120", CodexComposer, "/plan"},
		{"codex-0.163.0-slash-popup-120", CodexComposer, "/plan"},
		{"codex-0.163.0-plan-answered-120", CodexComposer, ""},
		{"codex-0.163.0-async-collapsed-120", CodexComposer, ""},
		{"codex-0.163.0-async-answered-midturn-120", CodexComposer, ""},
		{"codex-0.153.4-exec-approval-120", CodexApproval, ""},
		{"codex-0.163.0-exec-approval-120", CodexApproval, ""},
		{"codex-0.153.4-plan-question-120", CodexQuestion, ""},
		{"codex-0.153.4-plan-question-notes-120", CodexQuestion, ""},
		{"codex-0.163.0-plan-question-120", CodexQuestion, ""},
		{"codex-0.163.0-plan-question-2-120", CodexQuestion, ""},
		{"codex-0.163.0-async-expanded-120", CodexAsyncPane, ""},
		{"codex-0.153.4-transcript-pending-approval-120", CodexTranscript, ""},
	} {
		for _, ext := range []string{".ansi", ".txt"} {
			s := ReadCodex(fixture(t, c.name+ext))
			if s.View != c.view {
				t.Errorf("%s%s: view %q, want %q", c.name, ext, s.View, c.view)
			}
			if s.Draft != c.draft {
				t.Errorf("%s%s: draft %q, want %q", c.name, ext, s.Draft, c.draft)
			}
		}
	}
}

func TestReadCodexApproval(t *testing.T) {
	for _, name := range []string{"codex-0.153.4-exec-approval-120", "codex-0.163.0-exec-approval-120"} {
		a := ReadCodex(fixture(t, name+".txt")).Approval
		if a == nil {
			t.Fatalf("%s: no approval", name)
		}
		if a.Title != "Would you like to run the following command?" || a.Command != "curl -sI https://example.com | head -1" {
			t.Errorf("%s: title %q command %q", name, a.Title, a.Command)
		}
		if !strings.HasPrefix(a.Reason, "Allow this command to access ") || a.Detail != "Environment: local" {
			t.Errorf("%s: reason %q detail %q", name, a.Reason, a.Detail)
		}
		if len(a.Options) != 3 || a.Options[0].Label != "Yes, proceed" || !a.Options[0].Selected ||
			a.Options[1].Label != "Yes, and don't ask again for commands that start with `curl -sI https://example.com`" {
			t.Fatalf("%s: options %+v", name, a.Options)
		}
		if a.Role(RoleAllow).Key != "1" || a.Role(RoleAlways).Key != "2" || a.Role(RoleCancel).Key != "3" ||
			a.Role(RoleSession) != nil || a.Role(RoleDecline) != nil {
			t.Errorf("%s: roles %+v", name, a.Options)
		}
		// The same dialog in color has the same revision: the card is read plain, the answer checked either way.
		if c := ReadCodex(fixture(t, name+".ansi")).Approval; c == nil || c.Rev != a.Rev || a.Rev == "" {
			t.Errorf("%s: revision differs between reads", name)
		}
	}
}

// A narrow pane wraps the title, the command and an option; the reading joins them back.
func TestReadCodexApprovalWrapped(t *testing.T) {
	screen := strings.Join([]string{
		"• Running npm install left-pad",
		"",
		"",
		"  Would you like to run the following",
		"  command?",
		"",
		"  Reason: Install the package the",
		"  user asked for",
		"",
		"  $ npm install left-pad --save-exact",
		"  --no-audit",
		"",
		"› 1. Yes, proceed (y)",
		"  2. Yes, and don't ask again for this",
		"     command in this session (a)",
		"  3. No, continue without running it (d)",
		"  4. No, and tell Codex what to do",
		"     differently (esc)",
		"",
		"  Press enter to confirm or esc to",
		"  cancel",
	}, "\n")
	a := ReadCodex(screen).Approval
	if a == nil {
		t.Fatal("no approval")
	}
	if a.Title != "Would you like to run the following command?" || a.Reason != "Install the package the user asked for" ||
		a.Command != "npm install left-pad --save-exact--no-audit" {
		t.Errorf("title %q reason %q command %q", a.Title, a.Reason, a.Command)
	}
	if len(a.Options) != 4 || a.Role(RoleSession).Key != "2" || a.Role(RoleDecline).Key != "3" || a.Role(RoleCancel).Key != "4" ||
		a.Options[1].Label != "Yes, and don't ask again for this command in this session" {
		t.Errorf("options %+v", a.Options)
	}
}

func TestReadCodex0172ApprovalFooters(t *testing.T) {
	for _, title := range []string{
		"Would you like to run the following command?",
		`Do you want to approve network access to "example.com"?`,
		"Implement this plan?",
	} {
		for _, footer := range []string{
			"Press enter to confirm or esc to cancel",
			"enter confirm · esc cancel",
			"enter to submit · esc to cancel",
			"enter submit · esc cancel",
			"enter to submit", "enter submit", "esc to cancel", "esc cancel",
			"to confirm", "to cancel",
			"Press enter to\n  confirm or esc to\n  cancel",
		} {
			t.Run(title+"/"+footer, func(t *testing.T) {
				text := "  " + title + "\n\n  Reason: Contact the requested host\n\n" +
					"› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n\n  " + footer
				s := ReadCodex(text)
				if s.View != CodexApproval || s.Approval == nil {
					t.Fatalf("no approval: %+v", s)
				}
				a := s.Approval
				if a.Title != title || a.Reason != "Contact the requested host" || len(a.Options) != 2 ||
					!a.Options[0].Selected || a.Role(RoleAllow).Key != "1" || a.Rev == "" || s.Draft != "" {
					t.Fatalf("approval: %+v, draft %q", a, s.Draft)
				}
			})
		}
	}
}

func TestReadCodex0172ImplementPlan(t *testing.T) {
	text := "  Implement this plan?\n\n" +
		"› 1. Yes, implement this plan          Switch to Default and start coding\n" +
		"  2. Yes, clear context and implement  Fresh thread with this plan\n" +
		"  3. No, stay in Plan mode             Continue planning with the model\n\n"
	for _, footer := range []string{"enter select · esc back", "enter to select · esc to go back", ""} {
		s := ReadCodex(text + "  " + footer)
		if s.View != CodexApproval || s.Approval == nil || s.Approval.Title != "Implement this plan?" ||
			len(s.Approval.Options) != 3 || !s.Approval.Options[0].Selected || s.Draft != "" {
			t.Fatalf("footer %q: %+v", footer, s)
		}
	}
}

func TestNativeCodexApprovalSeparatesRuntimeAndTerminalDialogs(t *testing.T) {
	for title, native := range map[string]bool{
		"Would you like to run the following command?":            true,
		"Would you like to make the following edits?":             true,
		"Would you like to grant these permissions?":              true,
		"Would you like to send input to the existing terminal?":  true,
		"Would you like to send input to terminal 123?":           true,
		`Do you want to approve network access to "example.com"?`: true,
		"Would you like to trust the files in this folder?":       false,
		"Implement this plan?":                                    false,
		"Hooks need review":                                       false,
		"Do you want to install the new version?":                 false,
	} {
		text := title + "\n\n› 1. Yes, proceed\n  2. No, and tell Codex what to do differently\n\nenter confirm · esc cancel"
		if got := NativeCodexApproval(text) != nil; got != native {
			t.Errorf("%q: native approval = %v, want %v", title, got, native)
		}
	}
}

func TestReadCodex0172QuestionFooters(t *testing.T) {
	text := "  Question 1/2 (2 unanswered)\n  Which color should the banner be?\n\n" +
		"  › 1. Red                warm\n    2. Blue               calm\n" +
		"    3. None of the above  Optionally, add details in notes (tab)\n\n"
	for _, footer := range []string{
		"tab to add notes | enter to submit answer | esc to interrupt",
		"enter submit | esc cancel", "enter to submit | esc to cancel",
		"enter to submit", "enter submit", "esc to cancel", "esc cancel",
		"enter to\n  submit answer | esc to\n  cancel",
	} {
		s := ReadCodex(text + "  " + footer)
		if s.View != CodexQuestion || s.Question == nil {
			t.Fatalf("footer %q: no question: %+v", footer, s)
		}
		q := s.Question
		if q.Index != 1 || q.Total != 2 || q.Question != "Which color should the banner be?" ||
			len(q.Options) != 3 || q.Options[0].Description != "warm" || q.Other().Key != "3" || s.Draft != "" {
			t.Fatalf("footer %q: question %+v, draft %q", footer, q, s.Draft)
		}
	}
}

func TestReadCodex0172PlainScreenPlaceholders(t *testing.T) {
	footer := "\n\n  GPT-6 low · ~/project\n  ? for shortcuts\n"
	for _, placeholder := range []string{CodexPlaceholder, "Ask a follow-up question"} {
		for _, tc := range []struct{ name, text, want string }{
			{"plain", placeholder, ""},
			{"plain reset", "\x1b[0m" + placeholder + "\x1b[0m", ""},
			{"plain wrapped", strings.Replace(placeholder, " ", "\n  ", 1), ""},
			{"dim", "\x1b[2m" + placeholder + "\x1b[0m", ""},
			{"typed", "\x1b[37m" + placeholder + "\x1b[0m", placeholder},
			{"typed prefix", placeholder + " about this project", placeholder + " about this project"},
			{"typed multiline", placeholder + "\n  keep this text", placeholder + "\nkeep this text"},
		} {
			t.Run(placeholder+"/"+tc.name, func(t *testing.T) {
				s := ReadCodex("› " + tc.text + footer)
				if s.View != CodexComposer || s.Draft != tc.want {
					t.Fatalf("view %q draft %q, want composer draft %q", s.View, s.Draft, tc.want)
				}
			})
		}
	}
}

func TestReadCodex0172DialogHistory(t *testing.T) {
	for _, tc := range []struct{ name, text, view string }{
		{"plan in history", "  Implement this plan?\n› 1. Yes, implement this plan\n  2. No, stay in Plan mode\n\n" +
			"• Done.\n\n› Ask a follow-up question\n\n  ? for shortcuts\n", CodexComposer},
		{"approval before question", "  Would you like to run the following command?\n\n• Done.\n\n" +
			"  Question 1/1\n  Choose a color.\n\n  › 1. Red\n    2. Blue\n\n  enter submit · esc cancel\n", CodexQuestion},
		{"generic picker", "  Choose a model\n› 1. Default\n  2. Other\n\n  enter confirm · esc cancel\n", CodexDialog},
		{"transcript with plan", "T R A N S C R I P T\n  Implement this plan?\n› 1. Yes\n  2. No\n\n  q to quit\n", CodexTranscript},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if s := ReadCodex(tc.text); s.View != tc.view {
				t.Fatalf("view %q, want %q: %+v", s.View, tc.view, s)
			}
		})
	}
}

func TestReadCodexQuestion(t *testing.T) {
	for _, name := range []string{"codex-0.153.4-plan-question-120", "codex-0.163.0-plan-question-120"} {
		q := ReadCodex(fixture(t, name+".ansi")).Question
		if q == nil || q.Index != 1 || q.Total != 2 || q.Question != "Which color should the banner be?" {
			t.Fatalf("%s: %+v", name, q)
		}
		if len(q.Options) != 3 || q.Options[0].Label != "Red" || q.Options[0].Description != "warm" || !q.Options[0].Selected ||
			q.Other() == nil || q.Other().Key != "3" || q.Notes {
			t.Errorf("%s: options %+v notes %v", name, q.Options, q.Notes)
		}
	}
	q := ReadCodex(fixture(t, "codex-0.163.0-plan-question-2-120.txt")).Question
	if q == nil || q.Index != 2 || q.Question != "How tall should it be?" || q.Options[1].Label != "Large" {
		t.Errorf("second question: %+v", q)
	}
	q = ReadCodex(fixture(t, "codex-0.153.4-plan-question-notes-120.txt")).Question
	if q == nil || !q.Notes || q.NotesText != "" || q.Selected().Key != "3" {
		t.Errorf("notes open: %+v", q)
	}
}

// A message the user sent that starts with a number is history, not a picker: the box under it still reads.
func TestReadCodexHistoryNumbered(t *testing.T) {
	screen := "› 1. fix the login page\n\n• Done.\n\n› Ask Codex to do anything\n\n  gpt-6 low · /private/tmp/project\n"
	if s := ReadCodex(screen); s.View != CodexComposer || s.Draft != "" {
		t.Errorf("%+v", s)
	}
	picker := "› Ask Codex to do anything\n\n  Select model\n› 1. gpt-6 (current)\n  2. gpt-6-mini\n\n  Press enter to select\n"
	if s := ReadCodex(picker); s.View != CodexDialog {
		t.Errorf("picker: %+v", s)
	}
}

// Compact TUI layouts put the status directly below the composer, without a blank separating row.
func TestReadCodexComposerWithAdjacentFooter(t *testing.T) {
	footer := "  GPT-6.1-Sol xhigh · ~/project · Review project · Main [default]    Goal achieved (30m)\n" +
		"  ← for agents · ? for shortcuts                              ⚠ 2 warnings · f2 to view\n"
	for _, tc := range []struct{ name, composer, want string }{
		{"empty", "› Ask Codex to do anything\n", ""},
		{"typed", "› check the build\n", "check the build"},
		{"multiline", "› check the build\n  and keep my changes\n", "check the build\nand keep my changes"},
		{"footer-like draft", "› keep this text\n  GPT-6.1-Sol xhigh · /work/example\n  ← for agents · ? for shortcuts\n  and this final line\n", "keep this text\nGPT-6.1-Sol xhigh · /work/example\n← for agents · ? for shortcuts\nand this final line"},
		{"colored empty", "› \x1b[2mAsk Codex to do anything\x1b[0m\n", ""},
		{"colored real placeholder", "› \x1b[37mAsk Codex to do anything\x1b[0m\n", CodexPlaceholder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadCodex("• Done.\n\n" + tc.composer + footer)
			if s.View != CodexComposer || s.Draft != tc.want {
				t.Fatalf("view %q draft %q, want composer draft %q", s.View, s.Draft, tc.want)
			}
		})
	}
}

// A status row wider than the pane wraps onto indented rows above the shortcuts hint (#9977); all of them are footer.
func TestReadCodexComposerWithWrappedStatus(t *testing.T) {
	for _, f := range []struct{ name, footer string }{
		{"title wrapped", "  GPT-6.1-Sol max Fast · /home/me/work/example-project · Read the integration\n" +
			"  plan · Main [default]\n" +
			"  ← for agents · ? for shortcuts\n"},
		{"wrapped twice", "  GPT-6.1-Sol max Fast · /home/me/work/example-project\n" +
			"  · Read the integration plan for the example\n" +
			"  project · Main [default]\n" +
			"  ? for shortcuts\n"},
		{"wrapped before the path", "  GPT-6.1-Sol max Fast ·\n" +
			"  /home/me/work/a-very-long-worktree-path/example-project · Review · Main [default]\n" +
			"  ← for agents · ? for shortcuts\n"},
	} {
		for _, tc := range []struct{ name, composer, want string }{
			{"empty", "› Ask Codex to do anything\n", ""},
			{"typed", "› check the build\n", "check the build"},
			{"multiline", "› check the build\n  and keep my changes\n", "check the build\nand keep my changes"},
			{"colored empty", "› \x1b[2mAsk Codex to do anything\x1b[0m\n", ""},
		} {
			t.Run(f.name+"/"+tc.name, func(t *testing.T) {
				s := ReadCodex("• Done.\n\n" + tc.composer + f.footer)
				if s.View != CodexComposer || s.Draft != tc.want {
					t.Fatalf("view %q draft %q, want composer draft %q", s.View, s.Draft, tc.want)
				}
			})
		}
	}
}

// Indented rows above a shortcuts hint with no status row among the last few are a draft and stay protected.
func TestReadCodexDraftAboveHintWithoutStatus(t *testing.T) {
	for _, tc := range []struct{ name, screen, want string }{
		{"no status", "› keep this text\n  plan · Main [default]\n  ← for agents · ? for shortcuts\n",
			"keep this text\nplan · Main [default]\n← for agents · ? for shortcuts"},
		{"separator continuation", "› keep this\n  · /work/example\n  ? for shortcuts\n",
			"keep this\n· /work/example\n? for shortcuts"},
		{"text above a separator continuation", "› keep this\n  some text\n  · /work/example\n  ? for shortcuts\n",
			"keep this\nsome text\n· /work/example\n? for shortcuts"},
		{"status too far up", "› keep\n  GPT-6.1-Sol xhigh · /work/example\n  a\n  b\n  c\n  d\n  ? for shortcuts\n",
			"keep\nGPT-6.1-Sol xhigh · /work/example\na\nb\nc\nd\n? for shortcuts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadCodex("• Done.\n\n" + tc.screen)
			if s.View != CodexComposer || s.Draft != tc.want {
				t.Fatalf("view %q draft %q, want composer draft %q", s.View, s.Draft, tc.want)
			}
		})
	}
}

func TestReadCodexPasteWithHomeDirectoryWarningFooter(t *testing.T) {
	draft := "[Pasted Content 1101 chars]Keep the visible tail\nincluding its wrapped continuation."
	for _, footer := range []string{
		"  GPT-6.1-Sol xhigh · ~      ⚠ 4 warnings · f2 to view\n",
		"  GPT-6.1-Sol xhigh · ~\n  ← for agents · ? for shortcuts\n",
	} {
		s := ReadCodex("› [Pasted Content 1101 chars]Keep the visible tail\n  including its wrapped continuation.\n" + footer)
		if s.View != CodexComposer || s.Draft != draft {
			t.Fatalf("footer became draft: %+v", s)
		}
	}
}

// 0.166 can place the status and warning on one row, without a shortcuts row.
func TestReadCodexComposerWithSingleRowFooter(t *testing.T) {
	footer := "  GPT-6-Astra high Fast · ~/project · Review project                 ⚠ 1 warning · f2 to view\n"
	for _, tc := range []struct{ name, composer, want string }{
		{"empty", "› Ask Codex to do anything\n", ""},
		{"blank", "›\n", ""},
		{"typed", "› check the build\n", "check the build"},
		{"multiline", "› check the build\n  keep this line\n", "check the build\nkeep this line"},
		{"footer-like draft", "› keep this text\n" + footer + "  and this line\n", "keep this text\n" + strings.TrimSpace(footer) + "\nand this line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadCodex("• Done.\n\n" + tc.composer + footer)
			if s.View != CodexComposer || s.Draft != tc.want {
				t.Fatalf("view %q draft %q, want composer draft %q", s.View, s.Draft, tc.want)
			}
		})
	}
}

// The Codex 0.169 rate-limit picker ("Approaching rate limits", footer "enter select · esc back") is a dialog, and its
// first line is its own heading, not the conversation above it, which DialogHead would give (#7343).
func TestCodexDialogHeadRateLimitPicker(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "codex-0.169-rate-limit-picker.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := CodexDialogHead(string(b)); got != "Approaching rate limits" {
		t.Fatalf("head %q, want Approaching rate limits (DialogHead: %q)", got, DialogHead(Plain(string(b))))
	}
	for _, name := range []string{"codex-0.163.0-empty-120.txt", "codex-0.163.0-exec-approval-120.txt"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := CodexDialogHead(string(b)); got != "" {
			t.Fatalf("%s: head %q, want none", name, got)
		}
	}
}

func TestCodexNativeQueuedQuestion(t *testing.T) {
	for _, name := range []string{"codex-0.163.0-async-collapsed-120.txt", "codex-0.163.0-async-expanded-120.txt"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		s := ReadCodex(string(data))
		if strings.Contains(name, "collapsed") {
			if !s.AsyncReady || s.View != CodexComposer {
				t.Fatalf("entry: %+v", s)
			}
			if ReadCodex(strings.ReplaceAll(string(data), "⇧← to answer", "unknown shortcut")).AsyncReady {
				t.Fatal("unknown entry accepted")
			}
		} else {
			if s.Question == nil || s.Question.Question != "Which color should the banner be?" || len(s.Question.Options) != 4 {
				t.Fatalf("pane: %+v", s)
			}
			if ReadCodex(strings.ReplaceAll(string(data), "enter submit", "unknown action")).Question != nil {
				t.Fatal("unknown pane accepted")
			}
		}
	}
}

func TestCodexNativeQueuedQuestionWrappedFooter(t *testing.T) {
	data, err := os.ReadFile("testdata/codex-0.163.0-async-expanded-120.txt")
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	for _, footer := range []string{"enter submit   ^] skip\n  shift+→ main prompt", "enter submit   ^] skip   shift+→\n  main prompt"} {
		text := strings.ReplaceAll(original, "enter submit   ⌃] skip   ⇧→ main prompt", footer)
		got := ReadCodex(text)
		if got.View != CodexAsyncPane || got.Question == nil || got.Question.Question != "Which color should the banner be?" {
			t.Fatalf("wrapped footer not recognized: %+v", got)
		}
		if ReadCodex(text+"\n  unexpected editor").Question != nil {
			t.Fatal("unknown trailing editor accepted")
		}
	}
}

// Codex 0.174+ frames the composer between column-0 horizontal rules and may render the status bar
// and footer hints indented or at column 0, including wrapped status rows on narrow panes.
func TestReadCodex0174RuledComposer(t *testing.T) {
	const rule = "──────────────────────────────────────────────────────\n"
	footers := []struct {
		name   string
		footer string
	}{
		{"unindented_status", "GPT-6.2-Sol max · /path/to/repo\n"},
		{"unindented_home_status", "GPT-6.2-Sol max · ~\n"},
		{"unindented_tilde_path", "GPT-6.2-Sol max · ~/workspace/project\n"},
		{"unindented_status_and_shortcuts", "GPT-6.2-Sol max · /path/to/repo\n← for agents · ? for shortcuts\n"},
		{"unindented_status_and_warning", "GPT-6.2-Sol max · ~/workspace/project  ⚠ 1 warning · f2 to view\n"},
		{"indented_status_only", "  GPT-6.2-Sol max · /path/to/repo\n"},
		{"indented_status_and_full_footer", "  GPT-6.2-Sol max · /path/to/repo\n  ← for agents · ? for shortcuts                 ⚠ 1 warning · f2 to view\n"},
		{"indented_status_and_warning_only", "  GPT-6.2-Sol max · /path/to/repo\n                                                 ⚠ 1 warning · f2 to view\n"},
		{"indented_status_and_plan_mode", "  GPT-6.2-Sol medium · /path/to/repo\n                                                                Plan mode\n"},
		{"indented_status_and_shortcuts_close", "  GPT-6.2-Sol medium · /path/to/repo\n  ? / esc close\n"},
		{"narrow_indented_wrapped_status", "  gpt-5.4 medium · /path/to/very-long-\n  project\n  ← for agents      ⚠ 1 warning · f2 to view\n"},
		{"narrow_unindented_midpath_wrap", "GPT-6.2-Sol max · /path/to/very-long-\nworkspace-dir\n"},
		{"narrow_unindented_wrap_before_path", "GPT-6.2-Sol max Fast ·\n/path/to/a-very-long-worktree/project\n← for agents · ? for shortcuts\n"},
		{"narrow_unindented_wrap_before_dot", "GPT-6.2-Sol max Fast\n· ~/workspace/project · Main [default]\n"},
		{"narrow_unindented_three_row_status", "GPT-6.2-Sol max · ~/workspace/project\n· Review the integration plan\n· Main [default]\n← for agents · ? for shortcuts\n"},
		{"empty_footer", ""},
	}
	for _, f := range footers {
		for _, tc := range []struct {
			name     string
			composer string
			want     string
		}{
			{"empty_placeholder", "› Ask Codex to do anything\n", ""},
			{"empty_followup", "› Ask a follow-up question\n", ""},
			{"empty_bare", "›\n", ""},
			{"empty_dim_ansi", "\x1b[1m\x1b[39m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n", ""},
			{"empty_wrapped_plain", "› Ask Codex to\n  do anything\n", ""},
			{"typed_placeholder_colored", "\x1b[1m›\x1b[0m \x1b[37mAsk Codex to do anything\x1b[0m\n", CodexPlaceholder},
			{"single_line_draft", "› check the build\n", "check the build"},
			{"multiline_draft", "› check the build\n  and keep my changes\n", "check the build\nand keep my changes"},
			{"multiline_blank_paragraph", "› first paragraph\n\n  second paragraph\n", "first paragraph\n\nsecond paragraph"},
			{"trailing_blank_before_rule", "› say hi\n\n", "say hi"},
			{"draft_with_indented_rule_and_footer_text", "› keep this text\n  ──────────────\n  GPT-6.2-Sol max · /path/to/repo\n  tab to queue message\n  and this final line\n",
				"keep this text\n──────────────\nGPT-6.2-Sol max · /path/to/repo\ntab to queue message\nand this final line"},
		} {
			t.Run(f.name+"/"+tc.name, func(t *testing.T) {
				s := ReadCodex("• Done.\n\n" + rule + tc.composer + rule + f.footer)
				if s.View != CodexComposer || s.Draft != tc.want {
					t.Fatalf("view=%q draft=%q, want composer draft %q", s.View, s.Draft, tc.want)
				}
			})
		}
	}

	t.Run("slash_popup_above_top_rule", func(t *testing.T) {
		screen := "› /plan  switch to Plan mode\n" + rule + "› /plan\n" + rule + "  GPT-6.2-Sol max · /path/to/repo\n"
		if s := ReadCodex(screen); s.View != CodexComposer || s.Draft != "/plan" {
			t.Fatalf("slash popup: %+v", s)
		}
	})

	t.Run("top_rule_clipped_off_top", func(t *testing.T) {
		screen := "› long draft first line\n  second line\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n"
		if s := ReadCodex(screen); s.View != CodexComposer || s.Draft != "long draft first line\nsecond line" {
			t.Fatalf("clipped top rule: %+v", s)
		}
	})
}

func TestReadCodex0174WorkingAndFooterVariants(t *testing.T) {
	const rule = "──────────────────────────────────────────────────────\n"
	for _, tc := range []struct {
		name       string
		screen     string
		wantDraft  string
		working    bool
		compacting bool
	}{
		{
			name:   "idle_unindented_status",
			screen: "• Done.\n\n" + rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
		},
		{
			name:    "working_bullet_above_rule",
			screen:  "• Working (2s • esc to interrupt)\n\n" + rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			working: true,
		},
		{
			name:    "working_hollow_spinner_above_rule",
			screen:  "◦ Reconnecting... 2/5 (1s • esc to interrupt)\n\n" + rule + "› Ask Codex to do anything\n" + rule + "  GPT-6.2-Sol max · /path/to/repo\n",
			working: true,
		},
		{
			name:       "compacting_above_rule",
			screen:     "• Compacting context\n\n" + rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			working:    true,
			compacting: true,
		},
		{
			name:    "working_unindented_single_row_queue",
			screen:  rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo · tab to queue message\n",
			working: true,
		},
		{
			name:    "working_unindented_two_row_queue",
			screen:  rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\ntab to queue message\n",
			working: true,
		},
		{
			name:    "working_indented_agents_and_queue",
			screen:  rule + "› Ask Codex to do anything\n" + rule + "  GPT-6.2-Sol max · ~/workspace/project\n  ← for agents · tab to queue message\n",
			working: true,
		},
		{
			name:      "draft_containing_queue_hint_is_not_working",
			screen:    "• Done.\n\n" + rule + "› keep this\n  GPT-6.2-Sol max · /path/to/repo · tab to queue message\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			wantDraft: "keep this\nGPT-6.2-Sol max · /path/to/repo · tab to queue message",
			working:   false,
		},
		{
			name:    "history_containing_queue_hint_is_not_working",
			screen:  "› GPT-6.2-Sol max · /path/to/repo · tab to queue message\n\n• Noted.\n\n" + rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			working: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadCodex(tc.screen)
			if s.View != CodexComposer || s.Draft != tc.wantDraft || s.Working != tc.working || s.Compacting != tc.compacting {
				t.Fatalf("got %+v, want composer draft=%q working=%v compacting=%v", s, tc.wantDraft, tc.working, tc.compacting)
			}
		})
	}
}

func TestReadCodex0174NegativesAndDialogs(t *testing.T) {
	const rule = "──────────────────────────────────────────────────────\n"

	for _, tc := range []struct {
		name   string
		screen string
		want   string
	}{
		{
			name:   "history_bullet_and_markdown_rule",
			screen: "› summarize the diff\n\n• Here is the summary:\n" + rule + "All tests passed.\n",
			want:   CodexUnknown,
		},
		{
			name:   "history_followed_by_rule_and_bullet",
			screen: "› check this section\n" + rule + "• Output after rule\n",
			want:   CodexUnknown,
		},
		{
			name:   "history_followed_by_bare_rule",
			screen: "› summarize this\n" + rule,
			want:   CodexUnknown,
		},
		{
			name:   "ruled_history_with_bullet_inside",
			screen: rule + "› user message\n• agent reply\n" + rule,
			want:   CodexUnknown,
		},
		{
			name:   "ruled_block_followed_by_bullet",
			screen: rule + "› some quoted line\n" + rule + "• Done.\n",
			want:   CodexUnknown,
		},
		{
			name:   "ruled_block_status_followed_by_bullet",
			screen: rule + "› some quoted line\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n• Done.\n",
			want:   CodexUnknown,
		},
		{
			name:   "history_bullet_between_prompt_and_status_rule",
			screen: "› show footer format\n\n• Example:\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			want:   CodexUnknown,
		},
		{
			name: "model_picker_0174",
			screen: "  Select Model and Effort\n\n\n" +
				"› 1. GPT-6.2-Sol    Fast, go-to model for coding and everyday work.\n" +
				"  2. GPT-6.2-Astra  Our most capable model for complex coding.\n" +
				"↓\n" +
				"  enter select · esc back\n",
			want: CodexDialog,
		},
		{
			name: "signin_screen_0174",
			screen: "  Welcome to Codex, OpenAI's command-line coding agent\n\n  Choose how you want to use Codex.\n\n" +
				"> 1. Sign in with ChatGPT\n  2. Sign in with Device Code\n\n  Press enter to continue\n",
			want: CodexDialog,
		},
		{
			name: "approval_under_history_rule",
			screen: "› run git status\n\n• Summary\n" + rule + "\n" +
				"  Would you like to run the following command?\n\n  Reason: Check repo state\n\n  $ git status\n\n" +
				"› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n",
			want: CodexApproval,
		},
		{
			name: "plan_in_history_above_0174_composer",
			screen: "  Implement this plan?\n› 1. Yes, implement this plan\n  2. No, stay in Plan mode\n\n• Done.\n\n" +
				rule + "› Ask a follow-up question\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n",
			want: CodexComposer,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ReadCodex(tc.screen)
			if s.View != tc.want {
				t.Fatalf("view=%q, want %q: %+v", s.View, tc.want, s)
			}
			if tc.name == "model_picker_0174" {
				if head := CodexDialogHead(tc.screen); head != "Select Model and Effort" {
					t.Fatalf("CodexDialogHead=%q, want Select Model and Effort", head)
				}
			}
			if tc.name == "plan_in_history_above_0174_composer" && s.Draft != "" {
				t.Fatalf("draft=%q, want empty", s.Draft)
			}
		})
	}

	// Markdown numbered list + blockquote above a 0.174 ruled composer must never read as a dialog.
	mdScreen := "› 1. Summarize checks\n\n• Summary:\n\n1. Check\n   > 1. Item one\n   > Press Enter to confirm.\n\n" +
		"  Worked for 12s • 3:37 PM\n\n" + rule + "› Ask Codex to do anything\n" + rule + "GPT-6.2-Sol max · /path/to/repo\n"
	if Choosing(mdScreen) || ParseDialog(mdScreen) != nil || DialogHead(mdScreen) != "" {
		t.Fatalf("idle 0.174 composer misread as dialog")
	}
	if s := ReadCodex(mdScreen); s.View != CodexComposer || s.Draft != "" {
		t.Fatalf("ReadCodex(mdScreen) = %+v, want empty composer", s)
	}
}

// Codex /goal turns the composer prompt from › into » while keeping the rest of the compact and ruled layouts.
func TestReadCodexGoalPrompt(t *testing.T) {
	const rule = "──────────────────────────────────────────────────────\n"
	unruledFooters := []struct {
		name   string
		footer string
	}{
		{
			name: "wrapped_status_pursuing_goal",
			footer: "  GPT-6.2-Sol ultra · ~/.persona/scratch/todo_example · Verify build coverage · Full Access ·\n" +
				"  Context 14% left · Main [default]\n" +
				"  ← for agents · ? for shortcuts                                           Pursuing goal (51m)\n",
		},
		{
			name: "wrapped_status_goal_achieved_with_warning",
			footer: "  GPT-6.2-Sol ultra · ~/workspace/example-task · Finish refactor · Full Access · Context 7% left ·\n" +
				"  Main [default]\n" +
				"  ← for agents · ? for shortcuts                     Goal achieved (1h 33m) · ⚠ 1 warning · f2 to view\n",
		},
		{
			name: "wrapped_status_standalone_goal_hint",
			footer: "  GPT-6.2-Sol ultra · ~/workspace/example-task · Main [default]\n" +
				"  Pursuing goal (12m)\n",
		},
		{
			name: "wrapped_status_goal_achieved_only",
			footer: "  GPT-6.2-Sol ultra · ~/workspace/example-task\n" +
				"  Goal achieved (16m)\n",
		},
		{
			name: "wrapped_status_goal_paused",
			footer: "  GPT-6.2-Sol xhigh · ~/workspace/example-task\n" +
				"  Goal paused (/goal resume)\n",
		},
	}

	for _, f := range unruledFooters {
		for _, tc := range []struct {
			name     string
			composer string
			want     string
		}{
			{"empty_placeholder", "» Ask Codex to do anything\n", ""},
			{"empty_bare", "»\n", ""},
			{"empty_dim_ansi", "\x1b[1;36m»\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n", ""},
			{"empty_all_dim_ansi", "\x1b[2m» Ask Codex to do anything\x1b[0m\n", ""},
			{"typed_placeholder_colored", "\x1b[1m»\x1b[0m \x1b[37mAsk Codex to do anything\x1b[0m\n", CodexPlaceholder},
			{"single_line_draft", "» check the build\n", "check the build"},
			{"multiline_draft", "» check the build\n  and run tests\n", "check the build\nand run tests"},
			{"leading_glyph_draft", "» » quoted\n", "» quoted"},
		} {
			t.Run("unruled/"+f.name+"/"+tc.name, func(t *testing.T) {
				s := ReadCodex("  Worked for 17m 59s • 11:51 AM\n" + tc.composer + f.footer)
				if s.View != CodexComposer || s.Draft != tc.want {
					t.Fatalf("view=%q draft=%q, want view=%q draft=%q", s.View, s.Draft, CodexComposer, tc.want)
				}
			})
		}
	}

	t.Run("unruled/working_active_goal", func(t *testing.T) {
		screen := "• Working (12s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close\n" +
			"  └ Tip: Use /hooks to view and manage lifecycle hooks.\n" +
			"» Ask Codex to do anything\n" +
			"  GPT-6.2-Sol ultra · ~/workspace/example-task · Full Access ·\n" +
			"  Context 14% left · Main [default]\n" +
			"  ← for agents · ? for shortcuts                                           Pursuing goal (51m)\n"
		s := ReadCodex(screen)
		if s.View != CodexComposer || s.Draft != "" || !s.Working {
			t.Fatalf("got %+v, want working empty composer", s)
		}
	})

	t.Run("unruled/footer_like_draft_stays_protected", func(t *testing.T) {
		screen := "• Done.\n\n" +
			"» keep this text\n" +
			"  GPT-6.2-Sol ultra · ~/workspace/example-task\n" +
			"  Pursuing goal (5m)\n" +
			"  and this final line\n" +
			"  GPT-6.2-Sol ultra · ~/workspace/example-task\n" +
			"  Pursuing goal (51m)\n"
		want := "keep this text\nGPT-6.2-Sol ultra · ~/workspace/example-task\nPursuing goal (5m)\nand this final line"
		s := ReadCodex(screen)
		if s.View != CodexComposer || s.Draft != want {
			t.Fatalf("view=%q draft=%q, want %q", s.View, s.Draft, want)
		}
	})

	t.Run("ruled_0174_goal_composer", func(t *testing.T) {
		footer := "GPT-6.2-Sol ultra · ~/workspace/example-task\nPursuing goal (12m)\n"
		for _, tc := range []struct {
			name     string
			composer string
			want     string
		}{
			{"empty_placeholder", "» Ask Codex to do anything\n", ""},
			{"empty_dim_ansi", "\x1b[1m»\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n", ""},
			{"single_line_draft", "» check the build\n", "check the build"},
			{"multiline_draft", "» check the build\n  and run tests\n", "check the build\nand run tests"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := ReadCodex("• Done.\n\n" + rule + tc.composer + rule + footer)
				if s.View != CodexComposer || s.Draft != tc.want {
					t.Fatalf("view=%q draft=%q, want view=%q draft=%q", s.View, s.Draft, CodexComposer, tc.want)
				}
			})
		}
	})

	t.Run("status_and_dialog_guards", func(t *testing.T) {
		if CodexStatusRow("» check foo · ~/proj") {
			t.Fatal("CodexStatusRow matched a » composer prompt row")
		}
		quotedPlan := "• Should we proceed?\n  Implement this plan?\n  Press enter to confirm or esc to cancel\n\n" +
			"» Ask Codex to do anything\n" +
			"  GPT-6.2-Sol ultra · ~/workspace/example-task\n" +
			"  Goal achieved (16m)\n"
		if s := ReadCodex(quotedPlan); s.View != CodexComposer || s.Draft != "" {
			t.Fatalf("quoted dialog text above » composer returned %+v", s)
		}
		if NoticeOnly("────────\n Notice header\n  » Wait\n\n Enter to continue · Esc to cancel\n") {
			t.Fatal("NoticeOnly matched a screen with an indented » row")
		}
	})
}
