package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// cardChange is a setting card's Summary without the lines settingcard.Text adds under the change, in any of
// the catalog's languages: what tests that predate them compare.
func cardChange(summary string) string {
	for _, l := range []i18n.Lang{"en", "zh-Hans", "ja"} {
		head, _, _ := strings.Cut(i18n.T(l, "assistant-settings_tool.card_context_setting", i18n.Args{"title": "\x00", "key": "\x00"}), "\x00")
		if i := strings.LastIndex(summary, "\n\n"+head); i >= 0 {
			return summary[:i]
		}
	}
	return summary
}

// A setting's card says which setting, why, in whose words and whether it can be undone, in the Summary every client
// already shows.
func TestASettingCardCarriesItsReasonQuoteAndUndo(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	l := s.lang(context.Background())
	value := `[{"slug":"shared-rules","title":"Shared rules","writers":{"roles":["main"]}}]`
	call := ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "c1", Arguments: json.RawMessage(
		`{"action":"set","key":"assistant.rulebooks","value":` + value + `,"reason":"Let the memory extension keep the shared rules",` +
			`"user_quote":"hand the shared rules to the memory extension"}`)}
	out := runSpeedTool11141(t, s, f, call, true)
	if out.card == nil {
		t.Fatalf("no card: %+v", out.result)
	}
	sum := out.card.Summary
	for _, want := range []string{
		"shared-rules",
		i18n.T(l, "assistant-settings_tool.card_context_setting", i18n.Args{"title": i18n.T(l, "assistant-settings_tool.title_rulebooks"), "key": "assistant.rulebooks"}),
		i18n.T(l, "assistant-settings_tool.card_context_reason", i18n.Args{"reason": "Let the memory extension keep the shared rules"}),
		i18n.T(l, "assistant-settings_tool.card_context_quote", i18n.Args{"quote": "hand the shared rules to the memory extension"}),
		i18n.T(l, "assistant-settings_tool.card_context_undo"),
	} {
		if !strings.Contains(sum, want) {
			t.Errorf("card summary lacks %q:\n%s", want, sum)
		}
	}
	if out.result.IsError {
		t.Fatalf("approved change failed: %+v", out.result)
	}
	if got := s.LoadRulebooks(context.Background()); len(got) != 1 || got[0].Slug != "shared-rules" {
		t.Fatalf("saved rulebooks = %+v", got)
	}
}

func TestASettingCardWithoutAReasonSaysSo(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	l := s.lang(context.Background())
	call := ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "c1", Arguments: json.RawMessage(
		`{"action":"set","key":"assistant.rulebooks","value":[{"slug":"shared-rules","title":"Shared rules"}]}`)}
	out := runSpeedTool11141(t, s, f, call, false)
	if out.card == nil || !strings.Contains(out.card.Summary, i18n.T(l, "assistant-settings_tool.card_context_no_reason")) {
		t.Fatalf("card: %+v", out.card)
	}
	if got := s.LoadRulebooks(context.Background()); len(got) != 0 {
		t.Fatalf("a declined change was saved: %+v", got)
	}
}

// The write gate's rulebook check: set up, and a conversation of its writer roles; anything else is no.
func TestRulebookWriterCheck(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	ctx := context.Background()
	if _, err := s.updateSettings(ctx, func(v *Settings) error {
		v.Main = "main-example"
		v.Rulebooks = []assistantwire.RulebookConfig{
			{Slug: "shared-rules", Title: "Shared rules", Writers: assistantwire.RulebookWriters{Roles: []string{"main"}}},
			{Slug: "app-only", Title: "App only", Writers: assistantwire.RulebookWriters{AppUI: true}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		book, conversation string
		want               bool
	}{
		{"shared-rules", "main-example", true},
		{"shared-rules", "server/main-example", true},
		{"shared-rules", "side-example", false},
		{"shared-rules", "", false},
		{"app-only", "main-example", false},
		{"not-set-up", "main-example", false},
		{"", "main-example", false},
	} {
		if got := s.rulebooks().WriterCheck(ctx, tc.book, tc.conversation); got != tc.want {
			t.Errorf("%s by %q = %v, want %v", tc.book, tc.conversation, got, tc.want)
		}
	}
}
