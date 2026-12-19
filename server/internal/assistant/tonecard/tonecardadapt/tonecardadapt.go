package tonecardadapt

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/tonecard"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Check is nil when set may be saved, or an *rpc.Error whose Code is assistantwire.CodeToneConflict (two bindings at
// one level could match one place) or assistantwire.CodeToneInvalid (a card or binding broke a rule), and whose
// Message names what broke: the bindings by their index and parts, a card by its index and name.
func Check(set assistantwire.ToneSet) error {
	_, err := parse(set)
	return err
}

// Resolve is the card set puts at place, with the revision, the surface, the speaker the surface fixes, the audience
// and the setting the place resolved with (given, or derived from its signals for one person or a group). Block and
// AssistantName are left for the caller. An invalid place, or a set Check refuses, resolves to no card.
func Resolve(set assistantwire.ToneSet, place assistantwire.TonePlace) assistantwire.ToneResolution {
	return ResolveIn(set, Bindings(set), place)
}

// Bindings is set's bindings, read and checked once, for ResolveIn to resolve many places with: none for a set Check
// refuses.
func Bindings(set assistantwire.ToneSet) tonecard.Bindings {
	bs, err := parse(set)
	if err != nil {
		return tonecard.NewBindings()
	}
	return bs
}

// ResolveIn is Resolve with bs, set's own bindings as Bindings read them.
func ResolveIn(set assistantwire.ToneSet, bs tonecard.Bindings, place assistantwire.TonePlace) assistantwire.ToneResolution {
	res := assistantwire.ToneResolution{Revision: set.Revision, Surface: place.Surface, Speaker: Speaker(place.Surface),
		Audience: place.Audience, Level: assistantwire.ToneLevelNone}
	p, ok := placeOf(place)
	if !ok {
		return res
	}
	var r resolution
	tonecard.Resolve(bs, p).Accept(&r)
	res.Level, res.Setting = r.level.level, r.setting.setting
	if r.card == "" {
		return res
	}
	for _, c := range set.Cards {
		if c.ID == r.card {
			c.Examples = slices.Clone(c.Examples)
			res.Card = &c
			return res
		}
	}
	res.Level = assistantwire.ToneLevelNone
	return res
}

// Setting is the setting signals derive (tonecard.DeriveSetting); a signal this adapter cannot read counts as
// unknown, which never makes the setting more casual.
func Setting(signals assistantwire.ToneSignals) assistantwire.ToneSetting {
	var w settingWord
	tonecard.DeriveSetting(signalsOf(signals)).Accept(&w)
	return w.setting
}

// Speaker is who speaks at surface: the owner in the first person on Inbox drafts, tone rewrites and channel
// replies, Persona to the owner elsewhere; empty for a surface this adapter does not know.
func Speaker(surface assistantwire.ToneSurface) assistantwire.ToneSpeaker {
	s, ok := surfaceOf(surface)
	switch {
	case !ok:
		return ""
	case s.SpeaksAsOwner():
		return assistantwire.ToneSpeakerAsOwner
	}
	return assistantwire.ToneSpeakerPersonaToOwner
}

// Defaults is the bindings the first save makes for cards: each card's default use binds it (owner: the owner's
// audience; outward: every setting; outward_casual: familiar; outward_formal: large_group and public_professional),
// and Agents always get an explicit no card. Two cards that claim one default binding are a tone_conflict *rpc.Error;
// a card whose id or default use cannot be read is a tone_invalid one.
func Defaults(cards []assistantwire.ToneCard) ([]assistantwire.ToneBinding, error) {
	bs := tonecard.NewDefaults()
	for i, c := range cards {
		if c.DefaultUse == "" {
			continue
		}
		use, id, err := defaultOf(i, c)
		if err != nil {
			return nil, err
		}
		next, f := outcome.Unpack(bs.WithDefault(use, id))
		if f != nil {
			return nil, &rpc.Error{Code: assistantwire.CodeToneConflict, Message: cardLabel(i, c) +
				" claims a default binding " + claimedBy(cards[:i], use, id) + " already has"}
		}
		bs = next
	}
	var w bindingsWire
	bs.Accept(&w)
	return w.bindings, nil
}

// defaultOf is the default use and the id of card i.
func defaultOf(i int, c assistantwire.ToneCard) (tonecard.DefaultUse, tonecard.CardID, error) {
	var noID tonecard.CardID
	use, ok := defaultUseOf(c.DefaultUse)
	if !ok {
		return use, noID, invalid(cardLabel(i, c) + ": unknown default use " + strconv.Quote(string(c.DefaultUse)))
	}
	id, f := outcome.Unpack(tonecard.ParseCardID(string(c.ID)))
	if f != nil {
		return use, noID, invalid(cardLabel(i, c) + ": " + describe(f))
	}
	return use, id, nil
}

// claimedBy names the earlier card whose default bindings clash with those use gives id.
func claimedBy(earlier []assistantwire.ToneCard, use tonecard.DefaultUse, id tonecard.CardID) string {
	for j, c := range earlier {
		prev, prevID, err := defaultOf(j, c)
		if c.DefaultUse == "" || err != nil {
			continue
		}
		bs, f := outcome.Unpack(tonecard.NewBindings().WithDefault(prev, prevID))
		if f != nil {
			continue
		}
		if _, f := outcome.Unpack(bs.WithDefault(use, id)); f != nil {
			return cardLabel(j, c)
		}
	}
	return "another card"
}

// parse is the bindings of set, or the *rpc.Error that says why set cannot be saved.
func parse(set assistantwire.ToneSet) (tonecard.Bindings, error) {
	none := tonecard.NewBindings()
	if len(set.Cards) > assistantwire.ToneCardsMost {
		return none, invalid("a set holds at most " + strconv.Itoa(assistantwire.ToneCardsMost) + " cards")
	}
	if len(set.Bindings) > assistantwire.ToneBindingsMost {
		return none, invalid("a set holds at most " + strconv.Itoa(assistantwire.ToneBindingsMost) + " bindings")
	}
	ids := make(map[assistantwire.ToneCardID]bool, len(set.Cards))
	names := make(map[string]int, len(set.Cards))
	for i, c := range set.Cards {
		if problem := cardProblem(c); problem != "" {
			return none, invalid(cardLabel(i, c) + ": " + problem)
		}
		if ids[c.ID] {
			return none, invalid(cardLabel(i, c) + ": another card has the id " + strconv.Quote(string(c.ID)))
		}
		ids[c.ID] = true
		key := strings.ToLower(strings.TrimSpace(c.Name))
		if j, ok := names[key]; ok {
			return none, invalid(cardLabel(i, c) + ": " + cardLabel(j, set.Cards[j]) + " has the same name")
		}
		names[key] = i
	}
	bs := none
	held := make([]tonecard.Binding, 0, len(set.Bindings))
	for i, w := range set.Bindings {
		if w.Card != "" && !ids[w.Card] {
			return none, invalid(bindingLabel(i, w) + ": no card in the set has the id " + strconv.Quote(string(w.Card)))
		}
		b, f := outcome.Unpack(bindingOf(w))
		if f != nil {
			return none, invalid(bindingLabel(i, w) + ": " + describe(f))
		}
		next, f := outcome.Unpack(bs.With(b))
		if f != nil {
			for j, h := range held {
				if h.Clashes(b) {
					return none, &rpc.Error{Code: assistantwire.CodeToneConflict, Message: bindingLabel(j, set.Bindings[j]) +
						" and " + bindingLabel(i, w) + " are at the same level and could both match one place"}
				}
			}
			return none, invalid(bindingLabel(i, w) + ": " + describe(f))
		}
		bs, held = next, append(held, b)
	}
	return bs, nil
}

// cardProblem says what is wrong with c, or "" when nothing is.
func cardProblem(c assistantwire.ToneCard) string {
	if _, f := outcome.Unpack(tonecard.ParseCardID(string(c.ID))); f != nil {
		return describe(f)
	}
	switch {
	case c.Version < 0 || int64(c.Version) > assistantwire.ToneRevisionMost:
		return "version out of range"
	case strings.TrimSpace(c.Name) == "":
		return "no name"
	case utf8.RuneCountInString(c.Name) > assistantwire.ToneCardNameMost:
		return "name longer than " + strconv.Itoa(assistantwire.ToneCardNameMost) + " characters"
	case !plain(c.Name, false):
		return "name holds a control or invisible character"
	case strings.TrimSpace(c.Rules) == "":
		return "no rules"
	case utf8.RuneCountInString(c.Rules) > assistantwire.ToneCardRulesMost:
		return "rules longer than " + strconv.Itoa(assistantwire.ToneCardRulesMost) + " characters"
	case !plain(c.Rules, true):
		return "rules hold a control or invisible character"
	case len(c.Examples) > assistantwire.ToneCardExamplesMost:
		return "more than " + strconv.Itoa(assistantwire.ToneCardExamplesMost) + " examples"
	case len(c.Voice) > assistantwire.ToneRefMost || !plain(string(c.Voice), false):
		return "voice is not a valid voice id"
	case c.Source == "" || !c.Source.Valid():
		return "unknown source " + strconv.Quote(string(c.Source))
	case !c.DefaultUse.Valid():
		return "unknown default use " + strconv.Quote(string(c.DefaultUse))
	}
	for i, e := range c.Examples {
		at := "example " + strconv.Itoa(i)
		switch {
		case !e.Lang.Valid():
			return at + ": unknown language " + strconv.Quote(string(e.Lang))
		case strings.TrimSpace(e.Text) == "":
			return at + ": empty"
		case utf8.RuneCountInString(e.Text) > assistantwire.ToneCardExampleMost:
			return at + ": longer than " + strconv.Itoa(assistantwire.ToneCardExampleMost) + " characters"
		case !plain(e.Text, true):
			return at + ": holds a control or invisible character"
		}
	}
	return ""
}

// plain says whether s is UTF-8 a reader sees all of; lines allows line breaks (\n, \r) and tabs. The owner's
// confirmation card shows a card's text as it is, so nothing in it may be unseen there, read by a model, or start a
// line that looks like the card's own: control characters; format characters (bidirectional controls, zero-width
// spaces, tag characters) other than the zero-width joiner and non-joiner that emoji and some scripts need; line and
// paragraph separators; characters that draw as blank (the Hangul fillers, the braille blank, the combining grapheme
// joiner, the Khmer inherent vowels); the supplementary variation selectors; and a variation selector that does not
// directly follow a character it can vary (at the start, or after another selector).
func plain(s string, lines bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	prev := rune(-1)
	for _, r := range s {
		switch {
		case lines && (r == '\n' || r == '\t' || r == '\r'):
		case unicode.IsControl(r), unicode.In(r, unicode.Zl, unicode.Zp), r >= 0xE0100 && r <= 0xE01EF:
			return false
		case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x2800, r == 0x3164, r == 0xFFA0:
			return false
		case unicode.Is(unicode.Variation_Selector, r):
			if prev < 0 || unicode.Is(unicode.Variation_Selector, prev) || unicode.IsSpace(prev) || unicode.IsControl(prev) {
				return false
			}
		case unicode.Is(unicode.Cf, r) && r != 0x200C && r != 0x200D:
			return false
		}
		prev = r
	}
	return true
}

// bindingOf is the binding w describes; a word this adapter does not know goes in as the zero value, which tonecard
// refuses.
func bindingOf(w assistantwire.ToneBinding) outcome.Of[tonecard.Binding, tonecard.Fail] {
	var out outcome.Of[tonecard.Binding, tonecard.Fail]
	channel := opt.None[tonecard.Channel]()
	if w.Channel != "" {
		c, f := outcome.Unpack(tonecard.ParseChannel(string(w.Channel)))
		if f != nil {
			return out.Err(f)
		}
		channel = opt.Some(c)
	}
	conversation := opt.None[tonecard.Conversation]()
	if w.Conversation != "" {
		c, f := outcome.Unpack(tonecard.ParseConversation(string(w.Conversation)))
		if f != nil {
			return out.Err(f)
		}
		conversation = opt.Some(c)
	}
	contact := opt.None[tonecard.Contact]()
	if w.Contact != "" {
		c, f := outcome.Unpack(tonecard.ParseContact(string(w.Contact)))
		if f != nil {
			return out.Err(f)
		}
		contact = opt.Some(c)
	}
	card := opt.None[tonecard.CardID]()
	if w.Card != "" {
		c, f := outcome.Unpack(tonecard.ParseCardID(string(w.Card)))
		if f != nil {
			return out.Err(f)
		}
		card = opt.Some(c)
	}
	scope, f := outcome.Unpack(tonecard.NewScope(surfacePart(w.Surface), audiencePart(w.Audience), channel,
		settingPart(w.Setting)))
	if f != nil {
		return out.Err(f)
	}
	return tonecard.NewBinding(scope, conversation, contact, card)
}

// surfacePart is none for an empty word, the surface a known word names, and the zero Surface (which tonecard
// refuses) for a word this adapter does not know.
func surfacePart(w assistantwire.ToneSurface) opt.Option[tonecard.Surface] {
	if w == "" {
		return opt.None[tonecard.Surface]()
	}
	s, _ := surfaceOf(w)
	return opt.Some(s)
}

// audiencePart is surfacePart for an audience.
func audiencePart(w assistantwire.ToneAudience) opt.Option[tonecard.Audience] {
	if w == "" {
		return opt.None[tonecard.Audience]()
	}
	a, _ := audienceOf(w)
	return opt.Some(a)
}

// settingPart is surfacePart for a setting.
func settingPart(w assistantwire.ToneSetting) opt.Option[tonecard.Setting] {
	if w == "" {
		return opt.None[tonecard.Setting]()
	}
	s, _ := settingOf(w)
	return opt.Some(s)
}

// placeOf is the place w describes, and false when a part of it cannot be read.
func placeOf(w assistantwire.TonePlace) (tonecard.Place, bool) {
	var none tonecard.Place
	surface, ok := surfaceOf(w.Surface)
	if !ok {
		return none, false
	}
	audience := opt.None[tonecard.Audience]()
	if w.Audience != "" {
		a, ok := audienceOf(w.Audience)
		if !ok {
			return none, false
		}
		audience = opt.Some(a)
	}
	channel := opt.None[tonecard.Channel]()
	if w.Channel != "" {
		c, f := outcome.Unpack(tonecard.ParseChannel(string(w.Channel)))
		if f != nil {
			return none, false
		}
		channel = opt.Some(c)
	}
	p := tonecard.NewPlace(surface, audience, channel)
	if w.Setting != "" {
		s, ok := settingOf(w.Setting)
		if !ok {
			return none, false
		}
		p = p.InSetting(s)
	}
	p = p.WithSignals(signalsOf(w.Signals))
	if w.Conversation != "" {
		c, f := outcome.Unpack(tonecard.ParseConversation(string(w.Conversation)))
		if f != nil {
			return none, false
		}
		p = p.InConversation(c)
	}
	if w.Contact != "" {
		c, f := outcome.Unpack(tonecard.ParseContact(string(w.Contact)))
		if f != nil {
			return none, false
		}
		p = p.WithContact(c)
	}
	return p, true
}

// signalsOf is the signals w carries; a value this adapter cannot read is unknown.
func signalsOf(w assistantwire.ToneSignals) tonecard.Signals {
	chat := opt.None[tonecard.ChatShape]()
	switch w.Chat {
	case assistantwire.ToneChatDirect:
		chat = opt.Some(tonecard.ChatShapeDirect())
	case assistantwire.ToneChatGroup:
		chat = opt.Some(tonecard.ChatShapeGroup())
	case assistantwire.ToneChatTopic:
		chat = opt.Some(tonecard.ChatShapeTopic())
	case assistantwire.ToneChatAnnouncement:
		chat = opt.Some(tonecard.ChatShapeAnnouncement())
	case assistantwire.ToneChatBroadcast:
		chat = opt.Some(tonecard.ChatShapeBroadcast())
	case assistantwire.ToneChatMail:
		chat = opt.Some(tonecard.ChatShapeMail())
	}
	members := opt.None[tonecard.Members]()
	if w.Members != nil {
		if m, f := outcome.Unpack(tonecard.ParseMembers(*w.Members)); f == nil {
			members = opt.Some(m)
		}
	}
	days := opt.None[tonecard.OwnerDays]()
	if w.OwnerDays != nil {
		if d, f := outcome.Unpack(tonecard.ParseOwnerDays(*w.OwnerDays)); f == nil {
			days = opt.Some(d)
		}
	}
	reach := opt.None[tonecard.Reach]()
	switch w.Reach {
	case assistantwire.ToneReachInternal:
		reach = opt.Some(tonecard.ReachInternal())
	case assistantwire.ToneReachExternal:
		reach = opt.Some(tonecard.ReachExternal())
	}
	return tonecard.NewSignals(chat, members, days, reach)
}

// surfaceOf is the surface w names, and false for a word this adapter does not know.
func surfaceOf(w assistantwire.ToneSurface) (tonecard.Surface, bool) {
	switch w {
	case assistantwire.ToneSurfaceMainChat:
		return tonecard.SurfaceMainChat(), true
	case assistantwire.ToneSurfaceBriefing:
		return tonecard.SurfaceBriefing(), true
	case assistantwire.ToneSurfaceVoice:
		return tonecard.SurfaceVoice(), true
	case assistantwire.ToneSurfacePush:
		return tonecard.SurfacePush(), true
	case assistantwire.ToneSurfaceInboxDraft:
		return tonecard.SurfaceInboxDraft(), true
	case assistantwire.ToneSurfaceToneAdapt:
		return tonecard.SurfaceToneAdapt(), true
	case assistantwire.ToneSurfaceChannelReply:
		return tonecard.SurfaceChannelReply(), true
	}
	var unknown tonecard.Surface
	return unknown, false
}

// audienceOf is the audience w names, and false for a word this adapter does not know.
func audienceOf(w assistantwire.ToneAudience) (tonecard.Audience, bool) {
	switch w {
	case assistantwire.ToneAudienceOwner:
		return tonecard.AudienceOwner(), true
	case assistantwire.ToneAudienceContact:
		return tonecard.AudienceContact(), true
	case assistantwire.ToneAudienceGroup:
		return tonecard.AudienceGroup(), true
	case assistantwire.ToneAudienceAgent:
		return tonecard.AudienceAgent(), true
	}
	var unknown tonecard.Audience
	return unknown, false
}

// settingOf is the setting w names, and false for a word this adapter does not know.
func settingOf(w assistantwire.ToneSetting) (tonecard.Setting, bool) {
	switch w {
	case assistantwire.ToneSettingFamiliar:
		return tonecard.SettingFamiliar(), true
	case assistantwire.ToneSettingLargeGroup:
		return tonecard.SettingLargeGroup(), true
	case assistantwire.ToneSettingPublicProfessional:
		return tonecard.SettingPublicProfessional(), true
	}
	var unknown tonecard.Setting
	return unknown, false
}

// defaultUseOf is the default use w names, and false for an empty or unknown word.
func defaultUseOf(w assistantwire.ToneDefaultUse) (tonecard.DefaultUse, bool) {
	switch w {
	case assistantwire.ToneDefaultUseOwner:
		return tonecard.DefaultUseOwner(), true
	case assistantwire.ToneDefaultUseOutward:
		return tonecard.DefaultUseOutward(), true
	case assistantwire.ToneDefaultUseOutwardCasual:
		return tonecard.DefaultUseOutwardCasual(), true
	case assistantwire.ToneDefaultUseOutwardFormal:
		return tonecard.DefaultUseOutwardFormal(), true
	}
	var unknown tonecard.DefaultUse
	return unknown, false
}

// invalid is the tone_invalid error with message.
func invalid(message string) error {
	return &rpc.Error{Code: assistantwire.CodeToneInvalid, Message: message}
}

// cardLabel names card i for a message: its index and name.
func cardLabel(i int, c assistantwire.ToneCard) string {
	return "cards[" + strconv.Itoa(i) + "] " + strconv.Quote(c.Name)
}

// bindingLabel names binding i for a message: its index and every part it names.
func bindingLabel(i int, w assistantwire.ToneBinding) string {
	var parts []string
	for _, p := range [][2]string{{"surface", string(w.Surface)}, {"audience", string(w.Audience)},
		{"channel", string(w.Channel)}, {"setting", string(w.Setting)}, {"conversation", string(w.Conversation)},
		{"contact", string(w.Contact)}} {
		if p[1] != "" {
			parts = append(parts, p[0]+"="+strconv.Quote(p[1]))
		}
	}
	card := "no card"
	if w.Card != "" {
		card = "card=" + strconv.Quote(string(w.Card))
	}
	return "bindings[" + strconv.Itoa(i) + "] {" + strings.Join(append(parts, card), " ") + "}"
}

// describe is f for a message: each wrong part with its code.
func describe(f fail.Fail) string {
	var d failText
	f.Accept(&d)
	return strings.Join(d.lines, "; ")
}

// failText reads a failure into message lines.
type failText struct{ lines []string }

func (d *failText) VisitInvalid(code fail.Code, part fail.Part) {
	d.lines = append(d.lines, "invalid "+part.Wire()+" ("+code.Wire()+")")
}
func (d *failText) VisitRefused(code fail.Code) {
	d.lines = append(d.lines, "refused ("+code.Wire()+")")
}
func (d *failText) VisitMissing(code fail.Code) {
	d.lines = append(d.lines, "missing ("+code.Wire()+")")
}
func (d *failText) VisitConflict(code fail.Code) {
	d.lines = append(d.lines, "conflict ("+code.Wire()+")")
}

// resolution reads a resolution into its wire words.
type resolution struct {
	level   levelWord
	setting settingWord
	card    assistantwire.ToneCardID
}

func (r *resolution) VisitLevel(l tonecard.Level)     { l.Accept(&r.level) }
func (r *resolution) VisitSetting(s tonecard.Setting) { s.Accept(&r.setting) }
func (r *resolution) VisitCard(c tonecard.CardID)     { r.card = assistantwire.ToneCardID(c.Wire()) }

// bindingsWire reads a set of bindings into their wire form.
type bindingsWire struct {
	bindings []assistantwire.ToneBinding
	binding  bindingWire
}

func (w *bindingsWire) VisitBinding(b tonecard.Binding) {
	w.binding = bindingWire{}
	b.Accept(&w.binding)
	w.bindings = append(w.bindings, w.binding.binding)
}

// bindingWire reads one binding into its wire form.
type bindingWire struct {
	binding  assistantwire.ToneBinding
	surface  surfaceWord
	audience audienceWord
	setting  settingWord
}

func (w *bindingWire) VisitSurface(s tonecard.Surface) {
	s.Accept(&w.surface)
	w.binding.Surface = w.surface.surface
}

func (w *bindingWire) VisitAudience(a tonecard.Audience) {
	a.Accept(&w.audience)
	w.binding.Audience = w.audience.audience
}

func (w *bindingWire) VisitChannel(c tonecard.Channel) {
	w.binding.Channel = assistantwire.ToneChannel(c.Wire())
}

func (w *bindingWire) VisitSetting(s tonecard.Setting) {
	s.Accept(&w.setting)
	w.binding.Setting = w.setting.setting
}

func (w *bindingWire) VisitConversation(c tonecard.Conversation) {
	w.binding.Conversation = assistantwire.ToneConversation(c.Wire())
}

func (w *bindingWire) VisitContact(c tonecard.Contact) {
	w.binding.Contact = assistantwire.ToneContact(c.Wire())
}

func (w *bindingWire) VisitCard(c tonecard.CardID) {
	w.binding.Card = assistantwire.ToneCardID(c.Wire())
}

// surfaceWord is a surface as the wire spells it.
type surfaceWord struct{ surface assistantwire.ToneSurface }

func (w *surfaceWord) VisitMainChat()     { w.surface = assistantwire.ToneSurfaceMainChat }
func (w *surfaceWord) VisitBriefing()     { w.surface = assistantwire.ToneSurfaceBriefing }
func (w *surfaceWord) VisitVoice()        { w.surface = assistantwire.ToneSurfaceVoice }
func (w *surfaceWord) VisitPush()         { w.surface = assistantwire.ToneSurfacePush }
func (w *surfaceWord) VisitInboxDraft()   { w.surface = assistantwire.ToneSurfaceInboxDraft }
func (w *surfaceWord) VisitToneAdapt()    { w.surface = assistantwire.ToneSurfaceToneAdapt }
func (w *surfaceWord) VisitChannelReply() { w.surface = assistantwire.ToneSurfaceChannelReply }

// audienceWord is an audience as the wire spells it.
type audienceWord struct{ audience assistantwire.ToneAudience }

func (w *audienceWord) VisitOwner()   { w.audience = assistantwire.ToneAudienceOwner }
func (w *audienceWord) VisitContact() { w.audience = assistantwire.ToneAudienceContact }
func (w *audienceWord) VisitGroup()   { w.audience = assistantwire.ToneAudienceGroup }
func (w *audienceWord) VisitAgent()   { w.audience = assistantwire.ToneAudienceAgent }

// settingWord is a setting as the wire spells it.
type settingWord struct{ setting assistantwire.ToneSetting }

func (w *settingWord) VisitFamiliar()   { w.setting = assistantwire.ToneSettingFamiliar }
func (w *settingWord) VisitLargeGroup() { w.setting = assistantwire.ToneSettingLargeGroup }
func (w *settingWord) VisitPublicProfessional() {
	w.setting = assistantwire.ToneSettingPublicProfessional
}

// levelWord is a level as the wire spells it.
type levelWord struct{ level assistantwire.ToneLevel }

func (w *levelWord) VisitByConversation() { w.level = assistantwire.ToneLevelConversation }
func (w *levelWord) VisitByContact()      { w.level = assistantwire.ToneLevelContact }
func (w *levelWord) VisitBySetting()      { w.level = assistantwire.ToneLevelSetting }
func (w *levelWord) VisitByChannel()      { w.level = assistantwire.ToneLevelChannel }
func (w *levelWord) VisitBySurface()      { w.level = assistantwire.ToneLevelSurface }
func (w *levelWord) VisitByAudience()     { w.level = assistantwire.ToneLevelAudience }
func (w *levelWord) VisitNoBinding()      { w.level = assistantwire.ToneLevelNone }
