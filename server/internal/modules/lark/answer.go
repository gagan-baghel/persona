package lark

import (
	"context"
	"net/url"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// botAnswerCards is how many cards one answer takes at most; the rest is in the app.
const botAnswerCards = 5

// botAnswerPiece is how many runes one card of an answer holds: a card holds about 30 KB.
const botAnswerPiece = 6000

// answerCardMaxBytes bounds one complete answer card's JSON (the core's push uses the same bound).
const answerCardMaxBytes = assistantwire.AnswerCardMaxBytes

// answerCards lays out a final answer as the bot's cards: process panel on the first when steps != nil, foot and cut-short note on the last.
// The panel is outside RenderAnswer's body budget: measure the first card whole, halve steps to fit and drop them at zero
// (endHeader added at send fits the 2 KB margin). None for quiet. name names a bare-address button (nil: by host).
func answerCards(ctx context.Context, l i18n.Lang, name func(*url.URL) string, answer string, quiet bool, steps []string, foot string, pvact *botcard.PVactScope, up botcard.DiagramImageUploader) []botAnswerCard {
	if quiet {
		return nil
	}
	// Charts (persona-card) become numbers over the whole answer before it is cut into cards: cut first, a chart
	// longer than one card would read as nothing and leave an empty card.
	a := botcard.RenderAnswerWith(botcard.PersonaCards(answer), botAnswerPiece, botAnswerCards, name)
	a = botcard.AppendCompanionParts(ctx, a, answer, botAnswerCards, l, pvact, up) // native persona-view cards fill unused slots
	out := make([]botAnswerCard, len(a.Parts))
	for i, p := range a.Parts {
		last := i == len(a.Parts)-1
		build := func(panelSteps int) *botcard.Card {
			c := p.Card(answer)
			if i == 0 && steps != nil {
				addProcessPanel(l, c, steps, panelSteps)
			}
			p.Fill(c)
			if last {
				if a.Clipped {
					c.Note(i18n.T(l, "assistant-feishu_cards.only_beginning"))
				}
				c.Note(foot)
			}
			return c
		}
		c := build(0)
		if i == 0 && steps != nil {
			for n := min(processPanelStepsMost, len(steps)); n > 0; n /= 2 {
				if tried := build(n); len(tried.JSON()) <= answerCardMaxBytes {
					c = tried
					break
				}
			}
		}
		out[i] = botAnswerCard{card: c, fallback: botcard.AnswerFallbackText(p.Text, last, a.Clipped, i18n.T(l, "assistant-feishu_cards.only_beginning"), foot)}
	}
	return out
}
