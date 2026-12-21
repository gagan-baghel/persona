package lark

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The nudge under a card nobody answered (nudge.go, #6084): its line and its times. The sweep itself runs on the
// core's cards and clock, in the assistant's tests (feishu_nudge_test.go). All ids are placeholders.

// The line is one line, in the user's language: a long multi-line plan is cut to its first line.
func TestNudgeLineIsOneShortLine(t *testing.T) {
	s := newTestService(t, newFakeHub())
	ctx := context.Background()
	long := strings.Repeat("x", 300)
	for _, c := range []struct {
		name string
		ix   proto.Interaction
		want []string
	}{
		{"plan", proto.Interaction{Kind: proto.IxPlan, Plan: "1. Change the login\n2. Test it\n3. Ship"}, []string{"1. Change the login"}},
		{"question cut", proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: long}}}, nil},
		{"nothing to say", proto.Interaction{Kind: proto.IxQuestion}, nil},
		{"permission without a tool", proto.Interaction{Kind: proto.IxPermission}, nil},
	} {
		text := s.chat().nudgeText(ctx, c.ix)
		if strings.Contains(text, "\n") || len([]rune(text)) > 140 || text == "" {
			t.Errorf("%s: %q", c.name, text)
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) || strings.Contains(text, "Test it") {
				t.Errorf("%s: %q", c.name, text)
			}
		}
	}
	// All three languages have all the nudge lines and the context summary format.
	for _, l := range []i18n.Lang{"en", "zh-Hans", "ja"} {
		for _, key := range []string{"nudge", "nudge_permission", "nudge_permission_detail", "nudge_bare", "nudge_with_where",
			"nudge_permission_with_where", "nudge_permission_detail_with_where", "nudge_bare_with_where",
			"nudge_tag", "nudge_permission_target", "nudge_permission_sender", "nudge_permission_preview",
			"nudge_permission_open_to_approve", "ask_summary_with_where"} {
			got := i18n.T(l, "assistant-feishu_cards."+key,
				i18n.Args{"what": "W", "tool": "T", "where": "Task", "summary": "S", "detail": "D", "target": "Chat", "sender": "Bot", "preview": "Hi"})
			if got == "" || got == "assistant-feishu_cards."+key || strings.Contains(got, "{") {
				t.Errorf("%s has no complete %s: %q", l, key, got)
			}
		}
	}
}

// A nudge says which task or session waits, next to what it asks. The title comes from the same AskView as the card
// header; a permission nudge still names only that title and the tool, never the command, path, arguments or reason.
func TestNudgeLineNamesTheAskingTask(t *testing.T) {
	s := newTestService(t, newFakeHub())
	s.lang = "en"
	const task = "[Docs] Fix the guide"
	s.ch().view = func(proto.Interaction) assistantwire.AskView {
		return assistantwire.AskView{Agent: "worker", Task: task, Tool: "Bash"}
	}
	ctx := context.Background()
	permission := proto.Interaction{
		Kind:      proto.IxPermission,
		ToolName:  "Bash",
		Summary:   "SECRET-COMMAND-MARKER",
		Reason:    "SECRET-REASON-MARKER /private/SECRET-PATH",
		ToolInput: []byte(`{"command":"SECRET-ARG-MARKER"}`),
	}
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
		want string
	}{
		{"permission", permission, "permission to use Bash"},
		{"question", proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Choose the release window"}}}, "Choose the release window"},
		{"plan", proto.Interaction{Kind: proto.IxPlan, Plan: "Ship the release\nThen watch it"}, "Ship the release"},
		{"bare", proto.Interaction{Kind: proto.IxQuestion}, "Still waiting for you"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := s.chat().nudgeText(ctx, tc.ix)
			for _, want := range []string{"Still waiting for you:", task, tc.want} {
				if !strings.Contains(got, want) {
					t.Errorf("nudge %q lacks %q", got, want)
				}
			}
			if strings.Contains(got, "\n") || len([]rune(got)) > 140 {
				t.Errorf("nudge is not one short line: %q", got)
			}
		})
	}
	got := s.chat().nudgeText(ctx, permission)
	for _, secret := range []string{"SECRET-COMMAND-MARKER", "SECRET-REASON-MARKER", "SECRET-PATH", "SECRET-ARG-MARKER"} {
		if strings.Contains(got, secret) {
			t.Errorf("permission nudge leaked %q: %q", secret, got)
		}
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		s.lang = string(lang)
		text := s.chat().nudgeText(ctx, permission)
		if !strings.Contains(text, task) || !strings.Contains(text, "Bash") {
			t.Errorf("%s nudge lacks the task or tool: %q", lang, text)
		}
	}
}

// Without a real task or session title the nudge keeps its previous wording exactly; the core's generic Persona
// fallback carries no identifying information and is treated the same way as an empty view.
func TestNudgeLineWithoutAskTitleKeepsOriginal(t *testing.T) {
	s := newTestService(t, newFakeHub())
	s.lang = "en"
	ctx := context.Background()
	for _, view := range []assistantwire.AskView{{Tool: "Bash"}, {Agent: "Persona", Tool: "Bash"}} {
		s.ch().view = func(proto.Interaction) assistantwire.AskView { return view }
		permission := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash"}
		if got, want := s.chat().nudgeText(ctx, permission),
			i18n.T(i18n.En, "assistant-feishu_cards.nudge_permission", i18n.Args{"tool": "Bash"}); got != want {
			t.Errorf("permission nudge = %q, want original %q", got, want)
		}
		question := proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Choose one"}}}
		if got, want := s.chat().nudgeText(ctx, question),
			i18n.T(i18n.En, "assistant-feishu_cards.nudge", i18n.Args{"what": "Choose one"}); got != want {
			t.Errorf("question nudge = %q, want original %q", got, want)
		}
		bare := proto.Interaction{Kind: proto.IxQuestion}
		if got, want := s.chat().nudgeText(ctx, bare),
			i18n.T(i18n.En, "assistant-feishu_cards.nudge_bare"); got != want {
			t.Errorf("bare nudge = %q, want original %q", got, want)
		}
	}
}

// A long title and an unusually long tool name still leave the context visible and the nudge within its hard limit.
func TestNudgeLineWithLongAskTitleStaysShort(t *testing.T) {
	s := newTestService(t, newFakeHub())
	s.lang = "en"
	s.ch().view = func(proto.Interaction) assistantwire.AskView {
		return assistantwire.AskView{Task: "TASK-" + strings.Repeat("x", 300) + "\nSECOND-LINE"}
	}
	ix := proto.Interaction{Kind: proto.IxPermission, ToolName: strings.Repeat("Bash", 100)}
	got := s.chat().nudgeText(context.Background(), ix)
	if strings.Contains(got, "\n") || len([]rune(got)) > 140 || !strings.Contains(got, "TASK-") {
		t.Errorf("long nudge (%d runes) is not one short contextual line: %q", len([]rune(got)), got)
	}
}

func TestNudgeDeadlineAt(t *testing.T) {
	created := time.Date(2027, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		lifetime time.Duration
		want     time.Duration
		ok       bool
	}{
		{name: "half of a fifteen minute card", lifetime: 15 * time.Minute, want: 7*time.Minute + 30*time.Second, ok: true},
		{name: "five minute margin on a short card", lifetime: 8 * time.Minute, want: 3 * time.Minute, ok: true},
		{name: "two minute lower bound", lifetime: 4 * time.Minute, want: 2 * time.Minute, ok: true},
		{name: "shortest useful card", lifetime: 3 * time.Minute, want: 2 * time.Minute, ok: true},
		{name: "no room before expiry", lifetime: 2 * time.Minute},
		{name: "no lifetime", lifetime: 0},
		{name: "half of a long card", lifetime: time.Hour, want: 30 * time.Minute, ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := deadlineNudgeAt(created, created.Add(tc.lifetime))
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (at %s)", ok, tc.ok, got)
			}
			if ok && !got.Equal(created.Add(tc.want)) {
				t.Errorf("nudge at %s, want %s after creation", got.Sub(created), tc.want)
			}
		})
	}
	if _, ok := deadlineNudgeAt(created, time.Time{}); ok {
		t.Error("a card without a deadline has a deadline nudge")
	}
	if _, ok := deadlineNudgeAt(time.Time{}, created.Add(time.Hour)); ok {
		t.Error("a card without a creation time has a deadline nudge")
	}
}

// nudge_after is the hub's setting, in minutes: a hub that does not say is the default (an hour), 0 is off.
func TestNudgeAfterOfTheStatus(t *testing.T) {
	if n := nudgeAfterOf(FeishuStatus{}); n != time.Hour {
		t.Errorf("no setting = %v, want 1h", n)
	}
	zero := 0
	if n := nudgeAfterOf(FeishuStatus{NudgeAfter: &zero}); n != 0 {
		t.Errorf("0 = %v, want off", n)
	}
}
