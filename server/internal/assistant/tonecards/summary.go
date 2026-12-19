package tonecards

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Summary is the owner's confirmation card text in l, the whole change with nothing cut or folded. Its first line is
// the server's own outline (who asks; how many cards are added, changed and removed; how many bindings change, those
// at places that write as the owner counted apart), so the few lines a list row shows are never the proposer's words;
// then the one conversation it is about, a rollback, the proposer's reason as its own statement, then each card added or changed with everything it says (its rules,
// every example with its language, its voice), each card removed, and every binding added, pointed at another card or
// removed, in plain words. A card's text is shown as it is saved, its line breaks kept and indented under its card;
// the adapter refuses text a reader could not see (tonecardadapt.Check). Plan refuses a change whose Summary would be
// longer than ToneSummaryMost in any language (showable), so what the owner allows is always all on the card.
func (a Ask) Summary(l i18n.Lang) string {
	var lines []string
	if a.by != "" {
		lines = append(lines, i18n.T(l, "assistant-tone.summary_by_extension", i18n.Args{"extension": a.by, "outline": a.outline(l)}))
	} else {
		lines = append(lines, i18n.T(l, "assistant-tone.summary_by_owner", i18n.Args{"outline": a.outline(l)}))
	}
	if a.conversation != "" {
		lines = append(lines, i18n.T(l, "assistant-tone.conversation", i18n.Args{"conversation": string(a.conversation)}))
	}
	if a.rollback != 0 {
		lines = append(lines, i18n.T(l, "assistant-tone.rollback", i18n.Args{"revision": int64(a.rollback)}))
	}
	if r := oneLine(a.reason); r != "" && a.by != "" { // the proposer's own words, after what the server says
		lines = append(lines, i18n.T(l, "assistant-tone.reason_by_extension", i18n.Args{"extension": a.by, "reason": r}))
	} else if r != "" {
		lines = append(lines, i18n.T(l, "assistant-tone.reason", i18n.Args{"reason": r}))
	}
	lines = append(lines, a.cardChanges(l)...)
	if bindings := a.bindingChanges(l); len(bindings) > 0 {
		lines = append(append(lines, ""), bindings...)
	}
	return strings.Join(lines, "\n")
}

// outline is the change counted in l: cards added, changed and removed, and bindings changed with those at places
// that write as the owner (asOwnerPlace) counted apart; a part with nothing is left out.
func (a Ask) outline(l i18n.Lang) string {
	var added, changed, retired, bindings, asOwner int
	for _, card := range a.next.Cards {
		if k := cardIndex(a.base.Cards, card.ID); k < 0 {
			added++
		} else if a.base.Cards[k].Version != card.Version {
			changed++
		}
	}
	for _, card := range a.base.Cards {
		if cardIndex(a.next.Cards, card.ID) < 0 {
			retired++
		}
	}
	a.eachBindingChange(func(b assistantwire.ToneBinding) {
		bindings++
		if asOwnerPlace(b) {
			asOwner++
		}
	})
	var parts []string
	for _, p := range []struct {
		key string
		n   int
	}{{"outline_added", added}, {"outline_changed", changed}, {"outline_retired", retired}} {
		if p.n > 0 {
			parts = append(parts, i18n.T(l, "assistant-tone."+p.key, i18n.Args{"count": p.n}))
		}
	}
	if bindings > 0 {
		part := i18n.T(l, "assistant-tone.outline_bindings", i18n.Args{"count": bindings})
		if asOwner > 0 {
			part = i18n.T(l, "assistant-tone.outline_with_owner", i18n.Args{"bindings": part,
				"as_owner": i18n.T(l, "assistant-tone.outline_as_owner", i18n.Args{"count": asOwner})})
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, i18n.T(l, "assistant-tone.outline_separator"))
}

// showable is nil when the owner's card shows the whole change in every language, else the tone_too_large refusal.
func (a Ask) showable() error {
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if n := utf8.RuneCountInString(a.Summary(l)); n > assistantwire.ToneSummaryMost {
			return &rpc.Error{Code: assistantwire.CodeToneTooLarge, Message: "the owner's confirmation card would need " +
				itoa(n) + " characters to show the whole change, more than " + itoa(assistantwire.ToneSummaryMost) +
				": propose it in smaller parts"}
		}
	}
	return nil
}

// cardChanges are the cards the change adds, changes and removes: each added or changed one with everything it says,
// set off by an empty line.
func (a Ask) cardChanges(l i18n.Lang) []string {
	var out []string
	for _, card := range a.next.Cards {
		k := cardIndex(a.base.Cards, card.ID)
		switch {
		case k < 0:
			out = append(out, "", i18n.T(l, "assistant-tone.card_added", i18n.Args{"name": card.Name, "version": int64(card.Version)}))
		case a.base.Cards[k].Version != card.Version:
			out = append(out, "", i18n.T(l, "assistant-tone.card_changed", i18n.Args{"name": card.Name,
				"from": int64(a.base.Cards[k].Version), "to": int64(card.Version)}))
		default:
			continue
		}
		out = append(out, "  "+i18n.T(l, "assistant-tone.card_rules"))
		out = append(out, indented(card.Rules, "    ", "    ")...)
		if len(card.Examples) == 0 {
			out = append(out, "  "+i18n.T(l, "assistant-tone.card_examples_none"))
		} else {
			out = append(out, "  "+i18n.T(l, "assistant-tone.card_examples", i18n.Args{"count": len(card.Examples)}))
		}
		for i, e := range card.Examples {
			lead := "    " + itoa(i+1) + ". " + langWord(l, e.Lang) + " "
			out = append(out, indented(e.Text, lead, strings.Repeat(" ", utf8.RuneCountInString(lead)))...)
		}
		if card.Voice != "" {
			out = append(out, "  "+i18n.T(l, "assistant-tone.card_voice", i18n.Args{"voice": string(card.Voice)}))
		} else {
			out = append(out, "  "+i18n.T(l, "assistant-tone.card_voice_default"))
		}
	}
	for _, card := range a.base.Cards {
		if cardIndex(a.next.Cards, card.ID) < 0 {
			out = append(out, "", i18n.T(l, "assistant-tone.card_retired", i18n.Args{"name": card.Name}))
		}
	}
	return out
}

// indented is text's lines, the first after first and every other after rest, its line breaks (\r\n and \r too) kept
// as lines; an empty line stays empty.
func indented(text, first, rest string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []string
	for i, line := range strings.Split(text, "\n") {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		out = append(out, strings.TrimRight(prefix+line, " "))
	}
	return out
}

// langWord is the language an example is written in, as the owner reads it in l.
func langWord(l i18n.Lang, lang assistantwire.ToneLang) string {
	switch lang {
	case assistantwire.ToneLangEN:
		return i18n.T(l, "assistant-tone.lang_en")
	case assistantwire.ToneLangZHHans:
		return i18n.T(l, "assistant-tone.lang_zh_hans")
	case assistantwire.ToneLangJA:
		return i18n.T(l, "assistant-tone.lang_ja")
	}
	return string(lang)
}

// bindingChanges are every binding the change adds, points at another card and removes, by the place each names.
func (a Ask) bindingChanges(l i18n.Lang) []string {
	var out []string
	a.eachBindingChange(func(b assistantwire.ToneBinding) {
		_, kept := a.bindingAt(a.next.Bindings, b)
		switch {
		case !kept && b.Card == "":
			out = append(out, i18n.T(l, "assistant-tone.binding_stop_none", i18n.Args{"place": placeWords(l, b)}))
		case !kept:
			out = append(out, i18n.T(l, "assistant-tone.binding_stop", i18n.Args{"name": a.cardName(b.Card), "place": placeWords(l, b)}))
		case b.Card == "":
			out = append(out, i18n.T(l, "assistant-tone.binding_none", i18n.Args{"place": placeWords(l, b)}))
		default:
			out = append(out, i18n.T(l, "assistant-tone.binding_use", i18n.Args{"name": a.cardName(b.Card), "place": placeWords(l, b)}))
		}
	})
	return out
}

// eachBindingChange calls f with every binding of the next set that is new at its place or points at another card,
// then with every binding of the base set whose place the next set no longer names.
func (a Ask) eachBindingChange(f func(assistantwire.ToneBinding)) {
	for _, b := range a.next.Bindings {
		if old, ok := a.bindingAt(a.base.Bindings, b); !ok || old.Card != b.Card {
			f(b)
		}
	}
	for _, b := range a.base.Bindings {
		if _, ok := a.bindingAt(a.next.Bindings, b); !ok {
			f(b)
		}
	}
}

// bindingAt is the binding of set at b's place, if any.
func (a Ask) bindingAt(set []assistantwire.ToneBinding, b assistantwire.ToneBinding) (assistantwire.ToneBinding, bool) {
	k := slices.IndexFunc(set, func(o assistantwire.ToneBinding) bool { return samePlace(o, b) })
	if k < 0 {
		return assistantwire.ToneBinding{}, false
	}
	return set[k], true
}

// cardName is the card's name as the change leaves it, or as it was for a card the change removes.
func (a Ask) cardName(id assistantwire.ToneCardID) string {
	for _, cards := range [][]assistantwire.ToneCard{a.next.Cards, a.base.Cards} {
		if k := cardIndex(cards, id); k >= 0 {
			return cards[k].Name
		}
	}
	return string(id)
}

// samePlace says whether two bindings name the same place, whatever card each puts there.
func samePlace(a, b assistantwire.ToneBinding) bool {
	a.Card, b.Card = "", ""
	return a == b
}

// placeWords is the place a binding names in plain words, its parts joined by a middle dot.
func placeWords(l i18n.Lang, b assistantwire.ToneBinding) string {
	var parts []string
	switch b.Surface {
	case assistantwire.ToneSurfaceMainChat:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_main_chat"))
	case assistantwire.ToneSurfaceBriefing:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_briefing"))
	case assistantwire.ToneSurfaceVoice:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_voice"))
	case assistantwire.ToneSurfacePush:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_push"))
	case assistantwire.ToneSurfaceInboxDraft:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_inbox_draft"))
	case assistantwire.ToneSurfaceToneAdapt:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_tone_adapt"))
	case assistantwire.ToneSurfaceChannelReply:
		parts = append(parts, i18n.T(l, "assistant-tone.surface_channel_reply"))
	}
	switch b.Audience {
	case assistantwire.ToneAudienceOwner:
		parts = append(parts, i18n.T(l, "assistant-tone.audience_owner"))
	case assistantwire.ToneAudienceContact:
		parts = append(parts, i18n.T(l, "assistant-tone.audience_contact"))
	case assistantwire.ToneAudienceGroup:
		parts = append(parts, i18n.T(l, "assistant-tone.audience_group"))
	case assistantwire.ToneAudienceAgent:
		parts = append(parts, i18n.T(l, "assistant-tone.audience_agent"))
	}
	switch b.Setting {
	case assistantwire.ToneSettingFamiliar:
		parts = append(parts, i18n.T(l, "assistant-tone.setting_familiar"))
	case assistantwire.ToneSettingLargeGroup:
		parts = append(parts, i18n.T(l, "assistant-tone.setting_large_group"))
	case assistantwire.ToneSettingPublicProfessional:
		parts = append(parts, i18n.T(l, "assistant-tone.setting_public_professional"))
	}
	if b.Channel != "" {
		parts = append(parts, i18n.T(l, "assistant-tone.place_channel", i18n.Args{"channel": string(b.Channel)}))
	}
	if b.Conversation != "" {
		parts = append(parts, i18n.T(l, "assistant-tone.place_conversation", i18n.Args{"conversation": string(b.Conversation)}))
	}
	if b.Contact != "" {
		parts = append(parts, i18n.T(l, "assistant-tone.place_contact", i18n.Args{"contact": string(b.Contact)}))
	}
	return strings.Join(parts, " · ")
}

// Outward says whether the change can reach what is written as the owner (Inbox drafts, rewrites, channel replies):
// a binding added, changed or removed at a place where the owner speaks, or a card added, changed or removed that is
// bound at one. The owner's card for such a change is an outward decision.
func (a Ask) Outward() bool {
	changedCard := func(id assistantwire.ToneCardID) bool {
		k, j := cardIndex(a.base.Cards, id), cardIndex(a.next.Cards, id)
		return k < 0 || j < 0 || a.base.Cards[k].Version != a.next.Cards[j].Version
	}
	for _, set := range [][]assistantwire.ToneBinding{a.next.Bindings, a.base.Bindings} {
		for _, b := range set {
			if !asOwnerPlace(b) {
				continue
			}
			if (b.Card != "" && changedCard(b.Card)) || !slices.Contains(a.base.Bindings, b) || !slices.Contains(a.next.Bindings, b) {
				return true
			}
		}
	}
	return false
}

// asOwnerPlace says whether a binding can match a place where the owner speaks: its surface is one, or it names no
// surface and an audience other than the owner and Agents.
func asOwnerPlace(b assistantwire.ToneBinding) bool {
	if b.Surface != "" {
		return tonecardadapt.Speaker(b.Surface) == assistantwire.ToneSpeakerAsOwner
	}
	return b.Audience != assistantwire.ToneAudienceOwner && b.Audience != assistantwire.ToneAudienceAgent
}

// oneLine is s with its white space, line breaks included, collapsed to single spaces and control characters dropped.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
