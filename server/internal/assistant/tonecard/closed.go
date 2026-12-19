package tonecard

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Surface is where Persona speaks: the main chat, a briefing, a voice call or push text to the owner, or an Inbox
// draft, a tone rewrite or a channel reply written as the owner. Supervision, briefs for Agents and Agent-to-Agent
// messages are no surface. The zero Surface is no surface; only its constructors make one, and Accept raises a defect
// on it.
type Surface struct{ surface uint8 }

// SurfaceMainChat is the main chat, direction and side chats.
func SurfaceMainChat() Surface { return Surface{surface: 1} }

// SurfaceBriefing is a scheduled briefing or task in its own conversation.
func SurfaceBriefing() Surface { return Surface{surface: 2} }

// SurfaceVoice is a live voice call with the owner.
func SurfaceVoice() Surface { return Surface{surface: 3} }

// SurfacePush is notification and card text written for the owner.
func SurfacePush() Surface { return Surface{surface: 4} }

// SurfaceInboxDraft is an Inbox reply draft or the AI twin, in the owner's first person.
func SurfaceInboxDraft() Surface { return Surface{surface: 5} }

// SurfaceToneAdapt is a draft rewritten into the owner's voice.
func SurfaceToneAdapt() Surface { return Surface{surface: 6} }

// SurfaceChannelReply is a channel or extension reply sent as the owner.
func SurfaceChannelReply() Surface { return Surface{surface: 7} }

// SurfaceVisitor is told which surface it is.
type SurfaceVisitor interface {
	VisitMainChat()
	VisitBriefing()
	VisitVoice()
	VisitPush()
	VisitInboxDraft()
	VisitToneAdapt()
	VisitChannelReply()
}

// Accept tells v which surface it is; the zero Surface is a defect.
func (s Surface) Accept(v SurfaceVisitor) {
	switch s.surface {
	case 1:
		v.VisitMainChat()
	case 2:
		v.VisitBriefing()
	case 3:
		v.VisitVoice()
	case 4:
		v.VisitPush()
	case 5:
		v.VisitInboxDraft()
	case 6:
		v.VisitToneAdapt()
	case 7:
		v.VisitChannelReply()
	default:
		defect.Raise("tonecard.Surface.Accept", "the zero Surface")
	}
}

// SpeaksAsOwner says whether the words at s are the owner's own, in the first person; elsewhere Persona speaks to the
// owner. The surface fixes the speaker; a card never changes it. The zero Surface is a defect.
func (s Surface) SpeaksAsOwner() bool {
	if s == (Surface{}) {
		defect.Raise("tonecard.Surface.SpeaksAsOwner", "the zero Surface")
	}
	return s == SurfaceInboxDraft() || s == SurfaceToneAdapt() || s == SurfaceChannelReply()
}

// Audience is who reads the words: the owner, one other person, a group or an Agent. The zero Audience is no
// audience; only its constructors make one, and Accept raises a defect on it.
type Audience struct{ audience uint8 }

// AudienceOwner is the owner.
func AudienceOwner() Audience { return Audience{audience: 1} }

// AudienceContact is one other person.
func AudienceContact() Audience { return Audience{audience: 2} }

// AudienceGroup is a group of people.
func AudienceGroup() Audience { return Audience{audience: 3} }

// AudienceAgent is an Agent.
func AudienceAgent() Audience { return Audience{audience: 4} }

// AudienceVisitor is told which audience it is.
type AudienceVisitor interface {
	VisitOwner()
	VisitContact()
	VisitGroup()
	VisitAgent()
}

// Accept tells v which audience it is; the zero Audience is a defect.
func (a Audience) Accept(v AudienceVisitor) {
	switch a.audience {
	case 1:
		v.VisitOwner()
	case 2:
		v.VisitContact()
	case 3:
		v.VisitGroup()
	case 4:
		v.VisitAgent()
	default:
		defect.Raise("tonecard.Audience.Accept", "the zero Audience")
	}
}

// outward says whether words for a has a social setting: only people other than the owner do.
func (a Audience) outward() bool { return a == AudienceContact() || a == AudienceGroup() }

// Setting is the social setting of an outward message: familiar, a large group, or public and professional.
// The zero Setting is no setting; only its constructors make one, and Accept raises a defect on it.
type Setting struct{ setting uint8 }

// SettingFamiliar is a direct chat or small group the owner writes in often.
func SettingFamiliar() Setting { return Setting{setting: 1} }

// SettingLargeGroup is a bigger group, or a chat the owner rarely writes in.
func SettingLargeGroup() Setting { return Setting{setting: 2} }

// SettingPublicProfessional is an announcement or broadcast channel, an external or cross-organisation chat, or mail
// outside the owner's organisation.
func SettingPublicProfessional() Setting { return Setting{setting: 3} }

// SettingVisitor is told which setting it is.
type SettingVisitor interface {
	VisitFamiliar()
	VisitLargeGroup()
	VisitPublicProfessional()
}

// Accept tells v which setting it is; the zero Setting is a defect.
func (x Setting) Accept(v SettingVisitor) {
	switch x.setting {
	case 1:
		v.VisitFamiliar()
	case 2:
		v.VisitLargeGroup()
	case 3:
		v.VisitPublicProfessional()
	default:
		defect.Raise("tonecard.Setting.Accept", "the zero Setting")
	}
}

// Level is how specific the binding that decided a resolution is, most specific first: a conversation, a contact, a
// setting, a channel, a surface, an audience, or no binding at all. The zero Level is no level; only its constructors
// make one, and Accept raises a defect on it.
type Level struct{ level uint8 }

// LevelConversation is a binding that names a conversation.
func LevelConversation() Level { return Level{level: 1} }

// LevelContact is a binding that names a contact.
func LevelContact() Level { return Level{level: 2} }

// LevelSetting is a binding that names a setting and no conversation or contact.
func LevelSetting() Level { return Level{level: 3} }

// LevelChannel is a binding that names a channel and no setting, conversation or contact.
func LevelChannel() Level { return Level{level: 4} }

// LevelSurface is a binding that names a surface, with or without an audience, and nothing more specific.
func LevelSurface() Level { return Level{level: 5} }

// LevelAudience is a binding that names only an audience.
func LevelAudience() Level { return Level{level: 6} }

// LevelNone is no binding: no card applies.
func LevelNone() Level { return Level{level: 7} }

// ladder is every level a binding can have, most specific first.
func ladder() []Level {
	return []Level{LevelConversation(), LevelContact(), LevelSetting(), LevelChannel(), LevelSurface(), LevelAudience()}
}

// LevelVisitor is told which level it is.
type LevelVisitor interface {
	VisitByConversation()
	VisitByContact()
	VisitBySetting()
	VisitByChannel()
	VisitBySurface()
	VisitByAudience()
	VisitNoBinding()
}

// Accept tells v which level it is; the zero Level is a defect.
func (l Level) Accept(v LevelVisitor) {
	switch l.level {
	case 1:
		v.VisitByConversation()
	case 2:
		v.VisitByContact()
	case 3:
		v.VisitBySetting()
	case 4:
		v.VisitByChannel()
	case 5:
		v.VisitBySurface()
	case 6:
		v.VisitByAudience()
	case 7:
		v.VisitNoBinding()
	default:
		defect.Raise("tonecard.Level.Accept", "the zero Level")
	}
}

// ChatShape is the kind of chat a message goes to, as its channel reports it. Where the channel does not say, the
// shape is none (opt.None), never a value of its own. The zero ChatShape is no shape; only its constructors make one.
type ChatShape struct{ chatShape uint8 }

// ChatShapeDirect is a chat with one other person.
func ChatShapeDirect() ChatShape { return ChatShape{chatShape: 1} }

// ChatShapeGroup is a group chat.
func ChatShapeGroup() ChatShape { return ChatShape{chatShape: 2} }

// ChatShapeTopic is a topic inside a group.
func ChatShapeTopic() ChatShape { return ChatShape{chatShape: 3} }

// ChatShapeAnnouncement is an announcement channel.
func ChatShapeAnnouncement() ChatShape { return ChatShape{chatShape: 4} }

// ChatShapeBroadcast is a broadcast to many people.
func ChatShapeBroadcast() ChatShape { return ChatShape{chatShape: 5} }

// ChatShapeMail is mail.
func ChatShapeMail() ChatShape { return ChatShape{chatShape: 6} }

// Reach says whether a chat or address stays inside the owner's organisation. Where nothing says, the reach is none
// (opt.None). The zero Reach is no reach; only its constructors make one.
type Reach struct{ reach uint8 }

// ReachInternal stays inside the owner's organisation.
func ReachInternal() Reach { return Reach{reach: 1} }

// ReachExternal goes outside it: another organisation, or a cross-organisation chat.
func ReachExternal() Reach { return Reach{reach: 2} }

// DefaultUse is what a card is for when the first save makes the default bindings: the owner reads it, everything
// sent as the owner, the familiar setting only, or large groups and public or professional settings. A card with no
// default use gets no default binding. The zero DefaultUse is no use; only its constructors make one, and WithDefault
// raises a defect on it.
type DefaultUse struct{ defaultUse uint8 }

// DefaultUseOwner is a card for what the owner reads.
func DefaultUseOwner() DefaultUse { return DefaultUse{defaultUse: 1} }

// DefaultUseOutward is a card for everything sent as the owner, in every setting.
func DefaultUseOutward() DefaultUse { return DefaultUse{defaultUse: 2} }

// DefaultUseOutwardCasual is a card for the familiar setting: the casual register.
func DefaultUseOutwardCasual() DefaultUse { return DefaultUse{defaultUse: 3} }

// DefaultUseOutwardFormal is a card for large groups and public or professional settings: the rigorous register.
func DefaultUseOutwardFormal() DefaultUse { return DefaultUse{defaultUse: 4} }

// settings is the settings a card for an outward use is bound to by default; none for the owner's use.
func (u DefaultUse) settings() []Setting {
	switch u {
	case DefaultUseOutward():
		return []Setting{SettingFamiliar(), SettingLargeGroup(), SettingPublicProfessional()}
	case DefaultUseOutwardCasual():
		return []Setting{SettingFamiliar()}
	case DefaultUseOutwardFormal():
		return []Setting{SettingLargeGroup(), SettingPublicProfessional()}
	}
	return nil
}
