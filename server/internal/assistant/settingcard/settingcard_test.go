package settingcard

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestASettingCardContextIsShortOneLineAndKeepsSecretsOut(t *testing.T) {
	l := i18n.Lang("en")
	ctx := With(context.Background(), "why\nwith  a\tbreak "+strings.Repeat("x", 400), "the pin is 1234")
	got := Text(ctx, l, "PIN", "assistant.pin", "", true)
	if strings.Contains(got, "1234") || strings.Contains(got, "why") {
		t.Fatalf("a sensitive setting's card shows the reason or quote:\n%s", got)
	}
	if !strings.Contains(got, i18n.T(l, "assistant-settings_tool.card_context_undo")) {
		t.Fatalf("no undo line:\n%s", got)
	}
	got = Text(ctx, l, "Title", "assistant.x", proto.DecisionIrreversible, false)
	if !strings.Contains(got, i18n.T(l, "assistant-settings_tool.card_context_no_undo")) || strings.Contains(got, i18n.T(l, "assistant-settings_tool.card_context_undo")) {
		t.Fatalf("an irreversible setting must say it cannot be undone:\n%s", got)
	}
	if strings.Contains(got, "\t") || strings.Contains(got, "why\nwith") || !strings.Contains(got, "why with a break") {
		t.Fatalf("reason not on one line:\n%s", got)
	}
	if r := []rune(cleanLine(strings.Repeat("y", 1000))); len(r) != contextMost+1 {
		t.Fatalf("cut to %d runes", len(r))
	}
	for _, lang := range []i18n.Lang{"en", "zh-Hans", "ja"} {
		for _, key := range []string{"card_context_setting", "card_context_reason", "card_context_quote", "card_context_no_reason", "card_context_undo", "card_context_no_undo"} {
			if v := i18n.T(lang, "assistant-settings_tool."+key); v == "" || v == "assistant-settings_tool."+key {
				t.Errorf("%s: %s missing", lang, key)
			}
		}
	}
}

// A card without a reason or a quote says so; one with them shows each on its own line.
func TestASettingCardSaysWhyOrThatNoReasonWasGiven(t *testing.T) {
	l := i18n.Lang("en")
	if got := Text(context.Background(), l, "T", "k", "", false); !strings.Contains(got, i18n.T(l, "assistant-settings_tool.card_context_no_reason")) {
		t.Errorf("no reason:\n%s", got)
	}
	got := Text(With(context.Background(), "to save time", "please do it"), l, "T", "k", "", false)
	if !strings.Contains(got, "to save time") || !strings.Contains(got, "please do it") || !strings.HasPrefix(got, "\n\n") {
		t.Errorf("reason and quote:\n%q", got)
	}
}
