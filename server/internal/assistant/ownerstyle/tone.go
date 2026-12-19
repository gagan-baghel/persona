package ownerstyle

import (
	"cmp"
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The owner's tone cards in the owner style chain (docs/assistant/tone-cards.md). A draft written as the owner (an
// Inbox reply draft, the AI twin's reply, a tone adaptation) asks the tone cards for the card bound where it goes:
//
//  1. a card bound to this conversation or contact wins over everything: the samples are not read;
//  2. three or more of the owner's own recent lines in the conversation: the samples alone, as before cards;
//  3. the knowledge base's communication style of the chat or contact (with one or two samples);
//  4. the card bound at the setting, the channel, the surface or the audience, when there is no such style and fewer
//     than three samples, behind the same privacy refusals as the skeleton;
//  5. the English skeleton, only when no card applies.
//
// The place a draft goes is built from the Target alone, without a model: the surface, contact or group, the channel
// the source folds to, the conversation and contact as channel:id, and the signals the setting is derived from. A
// signal the target does not carry stays unknown, which the setting reads as the more formal one.

// SetTone gives the component the tone cards' resolver (the root's tonecards component). Without one no card ever
// applies and every draft is as it was before cards. It returns c, so the root sets it where it makes the component.
func (c *Component) SetTone(resolve func(context.Context, assistantwire.TonePlace) assistantwire.ToneResolution) *Component {
	c.tone = resolve
	return c
}

// toneCard is the guardrailed block of the card bound at p (Card) and the card itself as the ledger names it (Tone),
// none when none applies or there is no resolver. With personal only a binding for p's conversation or contact counts
// (the chain's first position).
func (c *Component) toneCard(ctx context.Context, p assistantwire.TonePlace, personal bool) Guidance {
	if c == nil || c.tone == nil || ctx.Err() != nil {
		return Guidance{}
	}
	r := c.tone(ctx, p)
	if personal && r.Level != assistantwire.ToneLevelConversation && r.Level != assistantwire.ToneLevelContact {
		return Guidance{}
	}
	return Guidance{Card: r.Block, Tone: outboundvoice.ToneCardOf(r)}
}

// ChatShape is the shape of the chat an inbox item came from, as the tone setting reads it: a direct chat, a topic
// group, a group, or unknown ("") when the item says none of them.
func ChatShape(direct, group, topic bool) assistantwire.ToneChatShape {
	switch {
	case direct:
		return assistantwire.ToneChatDirect
	case topic:
		return assistantwire.ToneChatTopic
	case group:
		return assistantwire.ToneChatGroup
	}
	return ""
}

// TonePlace is the place a draft for t goes to, exported so the AI twin's per-session style can name the same place.
// The surface is t's (the Inbox draft when unset); the audience is a contact for a direct chat or mail and a group
// otherwise; the channel is the source folded (the Lark family is lark); the conversation and the contact are
// channel:id; the signals carry the chat's shape and, for mail only, whether the peer is inside the owner's
// organisation. The number of members is never known here, and the days the owner wrote are filled in by the chain
// once the samples were read (nil until then).
func TonePlace(t Target) assistantwire.TonePlace {
	p := assistantwire.TonePlace{
		Surface:  cmp.Or(t.Surface, assistantwire.ToneSurfaceInboxDraft),
		Audience: assistantwire.ToneAudienceGroup,
		Channel:  toneChannel(t.Source),
		Signals:  assistantwire.ToneSignals{Chat: t.Chat, Reach: mailReach(t)},
	}
	if t.IsDirect || t.Chat == assistantwire.ToneChatDirect || t.Chat == assistantwire.ToneChatMail {
		p.Audience = assistantwire.ToneAudienceContact
	}
	if p.Channel == "" {
		return p
	}
	if id := strings.TrimSpace(t.Conversation); id != "" && toneRef(string(p.Channel)+":"+id) {
		p.Conversation = assistantwire.ToneConversation(string(p.Channel) + ":" + id)
	}
	if id := strings.TrimSpace(t.ContactID); id != "" && toneRef(string(p.Channel)+":"+id) {
		p.Contact = assistantwire.ToneContact(string(p.Channel) + ":" + id)
	}
	return p
}

// toneChannel is the channel a source speaks through: the Lark family folds to lark, any other source is its own id
// when that is a channel token ([a-z0-9._-], at most 64), else none.
func toneChannel(source string) assistantwire.ToneChannel {
	src := strings.ToLower(strings.TrimSpace(source))
	if IsLarkFamilySource(src) {
		return "lark"
	}
	if src == "" || len(src) > 64 {
		return ""
	}
	for _, r := range src {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '_' && r != '-' {
			return ""
		}
	}
	return assistantwire.ToneChannel(src)
}

// toneRef reports whether ref can name a conversation or contact in a place: at most ToneRefMost bytes of valid UTF-8
// with no control characters. One that cannot is left out, so the place stays valid and less specific bindings apply.
func toneRef(ref string) bool {
	if len(ref) > assistantwire.ToneRefMost || !utf8.ValidString(ref) {
		return false
	}
	return strings.IndexFunc(ref, unicode.IsControl) < 0
}

// mailReach is internal when t is mail between two addresses on the same domain and that domain is the owner's
// organisation's own, not a public mail provider's; unknown otherwise. Nothing else is ever guessed internal.
func mailReach(t Target) assistantwire.ToneReach {
	if t.Chat != assistantwire.ToneChatMail {
		return ""
	}
	peer, own := mailDomain(t.ContactID), mailDomain(t.Account)
	if peer == "" || peer != own || publicMailDomains[peer] {
		return ""
	}
	return assistantwire.ToneReachInternal
}

// mailDomain is addr's domain in lower case, "" when addr has none that looks like one (no dot, spaces or brackets).
func mailDomain(addr string) string {
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return ""
	}
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(addr[at+1:])), ".")
	if !strings.Contains(d, ".") || strings.ContainsAny(d, " \t<>\"'@,;") {
		return ""
	}
	return d
}

// publicMailDomains are public mail providers' domains: two people on one of them are not one organisation. It holds
// the providers extensions/mail/preset.go knows (which this package cannot import) and other common ones; a
// provider missing here could read two strangers as colleagues, so add one when it is found.
var publicMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "qq.com": true, "foxmail.com": true, "vip.qq.com": true,
	"163.com": true, "126.com": true, "yeah.net": true, "vip.163.com": true, "vip.126.com": true, "188.com": true,
	"outlook.com": true, "hotmail.com": true, "live.com": true, "msn.com": true, "icloud.com": true, "me.com": true,
	"mac.com": true, "yahoo.com": true, "yahoo.co.jp": true, "ymail.com": true, "aol.com": true, "proton.me": true,
	"protonmail.com": true, "pm.me": true, "gmx.com": true, "gmx.net": true, "gmx.de": true, "mail.com": true,
	"yandex.com": true, "yandex.ru": true, "mail.ru": true, "zoho.com": true, "fastmail.com": true, "hey.com": true,
	"tutanota.com": true, "sina.com": true, "sina.cn": true, "sohu.com": true, "139.com": true, "aliyun.com": true,
	"tom.com": true, "21cn.com": true, "naver.com": true, "daum.net": true, "hanmail.net": true, "outlook.jp": true,
	"hotmail.co.jp": true, "live.jp": true, "hotmail.co.uk": true, "live.cn": true, "docomo.ne.jp": true,
	"ezweb.ne.jp": true, "au.com": true, "softbank.ne.jp": true, "i.softbank.jp": true,
}
