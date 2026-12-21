// Package settingcard is the part of a setting's approval card under the change itself: which setting it is, why the
// assistant asks and in whose words, and whether it can be undone (docs/assistant/assistant.md "Setting cards"). It
// goes in the card's Summary, the text every client already shows, so an app that predates it shows it too.
// persona_settings takes the reason and the owner's words as optional inputs (reason, user_quote) and hands them on
// in the request's context (With); a card without them says no reason was given (Text).
//
//persona:layer library
package settingcard

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// contextMost is the most of a reason or a quote a card shows, in characters.
const contextMost = 300

type contextKey struct{}

type cardContext struct{ reason, quote string }

// With is ctx carrying what persona_settings was told about why it changes a setting.
func With(ctx context.Context, reason, quote string) context.Context {
	return context.WithValue(ctx, contextKey{}, cardContext{reason: cleanLine(reason), quote: cleanLine(quote)})
}

// cleanLine is s on one line, trimmed and cut to contextMost characters.
func cleanLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > contextMost {
		return string(r[:contextMost]) + "…"
	}
	return s
}

// Text is what a setting's card shows under the change, in l: the setting title, the reason and the owner's
// words when With gave them (never on a sensitive setting's card: they could carry what it redacts), and whether it can
// be undone. It starts with a blank line.
func Text(ctx context.Context, l i18n.Lang, title, key string, class proto.DecisionClass, sensitive bool) string {
	c, _ := ctx.Value(contextKey{}).(cardContext)
	if title == "" {
		title = key
	}
	lines := []string{i18n.T(l, "assistant-settings_tool.card_context_setting", i18n.Args{"title": title})}
	switch {
	case sensitive:
	case c.reason == "" && c.quote == "":
		lines = append(lines, i18n.T(l, "assistant-settings_tool.card_context_no_reason"))
	default:
		if c.reason != "" {
			lines = append(lines, i18n.T(l, "assistant-settings_tool.card_context_reason", i18n.Args{"reason": c.reason}))
		}
		if c.quote != "" {
			lines = append(lines, i18n.T(l, "assistant-settings_tool.card_context_quote", i18n.Args{"quote": c.quote}))
		}
	}
	undo := "assistant-settings_tool.card_context_undo"
	if class == proto.DecisionIrreversible {
		undo = "assistant-settings_tool.card_context_no_undo"
	}
	lines = append(lines, i18n.T(l, undo))
	return "\n\n" + strings.Join(lines, "\n")
}
