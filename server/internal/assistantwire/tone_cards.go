package assistantwire

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
)

// Tone cards and their bindings (docs/assistant/tone-cards.md): named cards that change only the wording of what
// Persona writes, bound to the places it speaks. The manager stores them, resolves the most specific binding for a
// place and renders the card inside a core guardrail. Extensions read a resolution with style.resolve (scope
// style.read) and propose a change with style.propose (scope style.write); a proposal is applied only after the owner
// allows it on the phone's confirmation card. The JSON names are the extensions' contract
// (schema/extension/style.schema.json).
const (
	MethodStyleResolve  = "style.resolve"
	MethodStylePropose  = "style.propose"
	MethodStyleProposal = "style.proposal"
	MethodStyleCurrent  = "style.current"
)

var (
	StyleResolveMethod  = buswire.Method[TonePlace, ToneResolution]{Name: MethodStyleResolve}
	StyleProposeMethod  = buswire.Method[ToneProposal, ToneProposalStatus]{Name: MethodStylePropose}
	StyleProposalMethod = buswire.Method[ToneProposalQuery, ToneProposalStatus]{Name: MethodStyleProposal}
	StyleCurrentMethod  = buswire.Method[ToneCurrentQuery, ToneSet]{Name: MethodStyleCurrent}
)

// The route voice and other full-token programs read a resolution through (GET, query parameters as in TonePlace).
func init() {
	Routes = append(Routes, "GET /api/v1/style/resolve")
}

// Bounds on what a card or a set may hold.
const (
	ToneCardNameMost     = 80    // runes in a card's name
	ToneCardRulesMost    = 2000  // runes in a card's rules
	ToneCardExampleMost  = 600   // runes in one example
	ToneCardExamplesMost = 12    // examples on one card
	ToneCardsMost        = 16    // cards in one set
	ToneBindingsMost     = 200   // bindings in one set
	ToneRefMost          = 256   // bytes in a channel, conversation or contact reference
	ToneReasonMost       = 500   // runes in a proposal's reason
	ToneBlockMost        = 6000  // runes in one rendered block
	ToneSummaryMost      = 30000 // runes in the owner's confirmation card, which shows the whole change
	ToneRevisionMost     = 1<<53 - 1
)

// ToneCardID names one card; it stays the same across the card's versions.
type ToneCardID string

// ToneRevision numbers one immutable state of every card and binding together; 0 is the empty state before any
// save. Each save, rollback included, makes the next revision.
type ToneRevision int64

// ToneCardVersion numbers one immutable version of one card, from 1.
type ToneCardVersion int64

// ToneVoiceID names a speech voice a card prefers where Persona speaks aloud; empty is the default voice.
type ToneVoiceID string

// ToneChannel is the channel a message goes through: app, voice, lark, wechat, mail, imessage or a connector or
// extension channel id. Lower case letters, digits and . _ - only.
type ToneChannel string

// ToneConversation names one conversation a binding may single out: a Persona session id, or a chat on a channel
// written channel:chat id. Opaque to the resolver.
type ToneConversation string

// ToneContact names one person a binding may single out, written channel:contact id. Opaque to the resolver.
type ToneContact string

// ToneApprovalID names the owner's confirmation card for one proposal.
type ToneApprovalID string

// ToneSurface is where Persona speaks. Supervision traffic, briefs for Agents (agent_start, task_plan,
// dispatch_start) and Agent-to-Agent messages are not surfaces: no card ever reaches them.
type ToneSurface string

const (
	ToneSurfaceMainChat     ToneSurface = "main_chat"     // the main chat, direction and side chats: Persona to the owner
	ToneSurfaceBriefing     ToneSurface = "briefing"      // a scheduled briefing or task in its own conversation
	ToneSurfaceVoice        ToneSurface = "voice"         // a live voice call with the owner
	ToneSurfacePush         ToneSurface = "push"          // notification and card text Persona writes for the owner
	ToneSurfaceInboxDraft   ToneSurface = "inbox_draft"   // Inbox reply drafts and the AI twin: the owner in first person
	ToneSurfaceToneAdapt    ToneSurface = "tone_adapt"    // rewriting a draft into the owner's voice
	ToneSurfaceChannelReply ToneSurface = "channel_reply" // public channel replies and extension replies sent as the owner
)

// ToneSurfaces is every surface, in the order people read them.
var ToneSurfaces = []ToneSurface{ToneSurfaceMainChat, ToneSurfaceBriefing, ToneSurfaceVoice, ToneSurfacePush,
	ToneSurfaceInboxDraft, ToneSurfaceToneAdapt, ToneSurfaceChannelReply}

// Valid reports whether s is a known surface.
func (s ToneSurface) Valid() bool {
	for _, x := range ToneSurfaces {
		if s == x {
			return true
		}
	}
	return false
}

// ToneAudience is who reads the words: the owner, one other person, a group, or an Agent.
type ToneAudience string

const (
	ToneAudienceOwner   ToneAudience = "owner"
	ToneAudienceContact ToneAudience = "contact"
	ToneAudienceGroup   ToneAudience = "group"
	ToneAudienceAgent   ToneAudience = "agent"
)

// Valid reports whether a is a known audience.
func (a ToneAudience) Valid() bool {
	switch a {
	case ToneAudienceOwner, ToneAudienceContact, ToneAudienceGroup, ToneAudienceAgent:
		return true
	}
	return false
}

// ToneSetting is the social setting of an outward message, derived without a model: familiar (a direct chat or small
// group the owner writes in often), large_group (a bigger group, or a chat the owner rarely writes in) and
// public_professional (announcement or broadcast channels, external or cross-organisation chats, mail outside the
// owner's organisation). A missing signal always moves to the more formal setting.
type ToneSetting string

const (
	ToneSettingFamiliar           ToneSetting = "familiar"
	ToneSettingLargeGroup         ToneSetting = "large_group"
	ToneSettingPublicProfessional ToneSetting = "public_professional"
)

// Valid reports whether s is a known setting.
func (s ToneSetting) Valid() bool {
	switch s {
	case ToneSettingFamiliar, ToneSettingLargeGroup, ToneSettingPublicProfessional:
		return true
	}
	return false
}

// ToneSpeaker is who speaks at a surface. The surface fixes it; a card never changes it.
type ToneSpeaker string

const (
	ToneSpeakerPersonaToOwner ToneSpeaker = "persona_to_owner"
	ToneSpeakerAsOwner        ToneSpeaker = "as_owner"
)

// ToneLevel is how specific the binding that decided a resolution is, most specific first.
type ToneLevel string

const (
	ToneLevelConversation ToneLevel = "conversation"
	ToneLevelContact      ToneLevel = "contact"
	ToneLevelSetting      ToneLevel = "setting"
	ToneLevelChannel      ToneLevel = "channel"
	ToneLevelSurface      ToneLevel = "surface"
	ToneLevelAudience     ToneLevel = "audience"
	ToneLevelNone         ToneLevel = "none"
)

// ToneCardSource is where a card's text came from. It is a label only; it never changes how the card binds.
type ToneCardSource string

const (
	ToneCardSourceHandWritten ToneCardSource = "hand_written"
	ToneCardSourceFromHistory ToneCardSource = "from_history"
	ToneCardSourceTemplate    ToneCardSource = "template"
	ToneCardSourceImport      ToneCardSource = "import"
)

// Valid reports whether s is a known source.
func (s ToneCardSource) Valid() bool {
	switch s {
	case ToneCardSourceHandWritten, ToneCardSourceFromHistory, ToneCardSourceTemplate, ToneCardSourceImport:
		return true
	}
	return false
}

// ToneDefaultUse is what a card is for when the first save makes the default bindings: owner (the owner reads it),
// outward (everything sent as the owner), outward_casual (the familiar setting) or outward_formal (large groups and
// public or professional settings). Empty is no default. It is read only by the save that starts from no bindings.
type ToneDefaultUse string

const (
	ToneDefaultUseOwner         ToneDefaultUse = "owner"
	ToneDefaultUseOutward       ToneDefaultUse = "outward"
	ToneDefaultUseOutwardCasual ToneDefaultUse = "outward_casual"
	ToneDefaultUseOutwardFormal ToneDefaultUse = "outward_formal"
)

// Valid reports whether u is empty or a known default use.
func (u ToneDefaultUse) Valid() bool {
	switch u {
	case "", ToneDefaultUseOwner, ToneDefaultUseOutward, ToneDefaultUseOutwardCasual, ToneDefaultUseOutwardFormal:
		return true
	}
	return false
}

// ToneLang is the language an example is written in: en, zh-Hans or ja.
type ToneLang string

const (
	ToneLangEN     ToneLang = "en"
	ToneLangZHHans ToneLang = "zh-Hans"
	ToneLangJA     ToneLang = "ja"
)

// Valid reports whether l is a known language.
func (l ToneLang) Valid() bool { return l == ToneLangEN || l == ToneLangZHHans || l == ToneLangJA }

// ToneChatShape is the kind of chat a message goes to, as the channel reports it; empty is unknown.
type ToneChatShape string

const (
	ToneChatDirect       ToneChatShape = "direct"
	ToneChatGroup        ToneChatShape = "group"
	ToneChatTopic        ToneChatShape = "topic"
	ToneChatAnnouncement ToneChatShape = "announcement"
	ToneChatBroadcast    ToneChatShape = "broadcast"
	ToneChatMail         ToneChatShape = "mail"
)

// Valid reports whether c is empty or a known chat shape.
func (c ToneChatShape) Valid() bool {
	switch c {
	case "", ToneChatDirect, ToneChatGroup, ToneChatTopic, ToneChatAnnouncement, ToneChatBroadcast, ToneChatMail:
		return true
	}
	return false
}

// ToneReach says whether a chat or address stays inside the owner's organisation; empty is unknown.
type ToneReach string

const (
	ToneReachInternal ToneReach = "internal"
	ToneReachExternal ToneReach = "external"
)

// Valid reports whether r is empty or a known reach.
func (r ToneReach) Valid() bool { return r == "" || r == ToneReachInternal || r == ToneReachExternal }

// ToneSignals are the facts a setting is derived from. Every field may be unknown; an unknown signal never makes a
// setting more casual.
type ToneSignals struct {
	Chat ToneChatShape `json:"chat,omitempty"`
	// Members counts the chat's members, the owner included; nil is unknown.
	Members *int `json:"members,omitempty"`
	// OwnerDays counts the distinct days in the last 30 on which the owner wrote in the chat; nil is unknown.
	OwnerDays *int      `json:"owner_days,omitempty"`
	Reach     ToneReach `json:"reach,omitempty"`
}

// ToneExample is one example of the card's wording in one language.
type ToneExample struct {
	Lang ToneLang `json:"lang"`
	Text string   `json:"text"`
}

// ToneCard is one version of one card.
type ToneCard struct {
	ID         ToneCardID      `json:"id"`
	Version    ToneCardVersion `json:"version"`
	Name       string          `json:"name"`
	Rules      string          `json:"rules"`
	Examples   []ToneExample   `json:"examples,omitempty"`
	Voice      ToneVoiceID     `json:"voice,omitempty"`
	Source     ToneCardSource  `json:"source"`
	DefaultUse ToneDefaultUse  `json:"default_use,omitempty"`
}

// ToneBinding puts a card at the places it names. An empty part matches any place; a binding names at most one of
// conversation and contact. An empty card is an explicit "no card" that stops less specific bindings.
type ToneBinding struct {
	Surface      ToneSurface      `json:"surface,omitempty"`
	Audience     ToneAudience     `json:"audience,omitempty"`
	Channel      ToneChannel      `json:"channel,omitempty"`
	Setting      ToneSetting      `json:"setting,omitempty"`
	Conversation ToneConversation `json:"conversation,omitempty"`
	Contact      ToneContact      `json:"contact,omitempty"`
	Card         ToneCardID       `json:"card,omitempty"`
}

// ToneSet is one revision: every card's current version and every binding. Revisions never change.
type ToneSet struct {
	Revision ToneRevision  `json:"revision"`
	At       time.Time     `json:"at,omitzero"`
	Cards    []ToneCard    `json:"cards"`
	Bindings []ToneBinding `json:"bindings"`
}

// TonePlace is a place Persona is about to speak at. Setting, when empty, is derived from Signals for the contact and
// group audiences; the owner and Agent audiences have no setting.
type TonePlace struct {
	Surface      ToneSurface      `json:"surface"`
	Audience     ToneAudience     `json:"audience,omitempty"`
	Channel      ToneChannel      `json:"channel,omitempty"`
	Setting      ToneSetting      `json:"setting,omitempty"`
	Signals      ToneSignals      `json:"signals,omitzero"`
	Conversation ToneConversation `json:"conversation,omitempty"`
	Contact      ToneContact      `json:"contact,omitempty"`
	// Lang picks the card's examples and the guardrail's language; empty is the owner's language.
	Lang ToneLang `json:"lang,omitempty"`
}

// ToneResolution is the card that speaks at a place, if any, with the guardrail block a prompt carries verbatim.
type ToneResolution struct {
	Revision ToneRevision `json:"revision"`
	Surface  ToneSurface  `json:"surface"`
	Speaker  ToneSpeaker  `json:"speaker"`
	Audience ToneAudience `json:"audience,omitempty"`
	// Setting is the setting the place resolved with (given or derived); empty for the owner and Agent audiences.
	Setting ToneSetting `json:"setting,omitempty"`
	Level   ToneLevel   `json:"level"`
	Card    *ToneCard   `json:"card,omitempty"`
	// Block is the rendered card inside the core guardrail, empty when no card applies.
	Block string `json:"block,omitempty"`
	// AssistantName is the name the owner gave the assistant; empty is the default (Persona).
	AssistantName string `json:"assistant_name,omitempty"`
}

// ToneCardDraft is a card a proposal adds or changes: an empty ID adds a new card; a known ID makes its next version.
type ToneCardDraft struct {
	ID         ToneCardID     `json:"id,omitempty"`
	Name       string         `json:"name"`
	Rules      string         `json:"rules"`
	Examples   []ToneExample  `json:"examples,omitempty"`
	Voice      ToneVoiceID    `json:"voice,omitempty"`
	Source     ToneCardSource `json:"source"`
	DefaultUse ToneDefaultUse `json:"default_use,omitempty"`
}

// ToneBindingsChange replaces every binding with Bindings; nil in a proposal keeps the bindings as they are.
type ToneBindingsChange struct {
	Bindings []ToneBinding `json:"bindings"`
}

// ToneProposal is one change an extension (or the owner's chat) asks to save. Base must be the current revision.
// RollbackTo, when set, makes a new revision equal to that earlier one and must come alone.
type ToneProposal struct {
	Base       ToneRevision        `json:"base"`
	Cards      []ToneCardDraft     `json:"cards,omitempty"`
	Retire     []ToneCardID        `json:"retire,omitempty"`
	Bindings   *ToneBindingsChange `json:"bindings,omitempty"`
	RollbackTo ToneRevision        `json:"rollback_to,omitempty"`
	// Conversation, when set, is the one conversation the owner asked about; the card names it.
	Conversation ToneConversation `json:"conversation,omitempty"`
	Reason       string           `json:"reason,omitempty"`
}

// ToneProposalState is where a proposal stands.
type ToneProposalState string

const (
	ToneProposalPending  ToneProposalState = "pending"
	ToneProposalApplied  ToneProposalState = "applied"
	ToneProposalDeclined ToneProposalState = "declined"
	ToneProposalExpired  ToneProposalState = "expired"
	ToneProposalFailed   ToneProposalState = "failed"
)

// ToneProposalStatus answers style.propose and style.proposal.
type ToneProposalStatus struct {
	Approval ToneApprovalID    `json:"approval_id"`
	State    ToneProposalState `json:"status"`
	// Revision is the revision the proposal made, once applied.
	Revision ToneRevision `json:"revision,omitempty"`
	// Reason says why a proposal failed, for the proposer.
	Reason string `json:"reason,omitempty"`
}

// ToneProposalQuery is style.proposal's params.
type ToneProposalQuery struct {
	Approval ToneApprovalID `json:"approval_id"`
}

// ToneCurrentQuery is style.current's params: an earlier revision to read, or 0 for the current one.
type ToneCurrentQuery struct {
	Revision ToneRevision `json:"revision,omitempty"`
}

// Codes a style call fails with.
const (
	CodeToneConflict = "tone_conflict" // two bindings at one level could match one place, or the base is stale
	CodeToneInvalid  = "tone_invalid"  // a card or binding broke a rule
	// CodeToneTooLarge: the owner's card could not show the whole change (ToneSummaryMost); propose it in parts.
	CodeToneTooLarge = "tone_too_large"
	// CodeToneBusy: the extension already has its most proposals waiting for the owner, or the owner declined one of
	// its proposals a short while ago; try later.
	CodeToneBusy = "tone_busy"
)

type toneCallerKey struct{}

// WithToneCaller carries the extension id a style call comes from, out of band (the extension manager sets it).
func WithToneCaller(ctx context.Context, extension string) context.Context {
	return context.WithValue(ctx, toneCallerKey{}, extension)
}

// ToneCaller is the extension a style call comes from, empty when it came from the owner's own device.
func ToneCaller(ctx context.Context) string {
	s, _ := ctx.Value(toneCallerKey{}).(string)
	return s
}
