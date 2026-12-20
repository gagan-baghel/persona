package history

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/textfmt"
)

var coordInternalIDRe = lazyre.New(`\b(?:todo_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|plan_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|ix_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|tc_[0-9a-fA-F]{8,}|sess_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|session_id=[a-zA-Z0-9_-]*[a-zA-Z0-9_]|session=[a-zA-Z0-9_-]*[a-zA-Z0-9_]|dir_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|obe_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|oc_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|ou_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|om_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|on_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|watch_[a-zA-Z0-9_-]*[a-zA-Z0-9_]|bind_[a-zA-Z0-9_-]*[a-zA-Z0-9_])\b`)

// CoordinationSend holds short read-only metadata for one recent delivered send to the same chat.
// Fields remain unexported to satisfy library domain rules; raw message bodies are never stored.
type CoordinationSend struct {
	at              time.Time
	connector       string
	identity        connectorwire.OutboundIdentity
	originKind      connectorwire.SentOriginKind
	samePayloadHash bool
}

// NewCoordinationSend constructs a CoordinationSend.
func NewCoordinationSend(at time.Time, connector string, identity connectorwire.OutboundIdentity, originKind connectorwire.SentOriginKind, samePayloadHash bool) CoordinationSend {
	return CoordinationSend{
		at:              at,
		connector:       strings.TrimSpace(connector),
		identity:        identity,
		originKind:      originKind,
		samePayloadHash: samePayloadHash,
	}
}

func (s CoordinationSend) At() time.Time                            { return s.at }
func (s CoordinationSend) Connector() string                        { return s.connector }
func (s CoordinationSend) Identity() connectorwire.OutboundIdentity { return s.identity }
func (s CoordinationSend) OriginKind() connectorwire.SentOriginKind { return s.originKind }
func (s CoordinationSend) SamePayloadHash() bool                    { return s.samePayloadHash }

// CoordinationBinding holds a sanitized read-only external binding label (no internal IDs).
type CoordinationBinding struct {
	targetKind string
	label      string
}

// NewCoordinationBinding constructs a CoordinationBinding.
func NewCoordinationBinding(targetKind, label string) CoordinationBinding {
	return CoordinationBinding{
		targetKind: sanitizeCoordKind(targetKind),
		label:      sanitizeCoordLabel(label),
	}
}

func (b CoordinationBinding) TargetKind() string { return b.targetKind }
func (b CoordinationBinding) Label() string      { return b.label }

// CoordinationInput bundles the privacy-safe coordination metadata rendered for prompts and cards.
type CoordinationInput struct {
	recentSends             []CoordinationSend
	pendingApprovalCount    int
	samePayloadPending      bool
	samePayloadRecentlySent bool
	bindings                []CoordinationBinding
}

// NewCoordinationInput constructs a CoordinationInput.
func NewCoordinationInput(
	recentSends []CoordinationSend,
	pendingApprovalCount int,
	samePayloadPending, samePayloadRecentlySent bool,
	bindings []CoordinationBinding,
) CoordinationInput {
	if pendingApprovalCount < 0 {
		pendingApprovalCount = 0
	}
	return CoordinationInput{
		recentSends:             slices.Clone(recentSends),
		pendingApprovalCount:    pendingApprovalCount,
		samePayloadPending:      samePayloadPending,
		samePayloadRecentlySent: samePayloadRecentlySent,
		bindings:                slices.Clone(bindings),
	}
}

func (in CoordinationInput) RecentSends() []CoordinationSend { return slices.Clone(in.recentSends) }
func (in CoordinationInput) PendingApprovalCount() int       { return in.pendingApprovalCount }
func (in CoordinationInput) SamePayloadPending() bool        { return in.samePayloadPending }
func (in CoordinationInput) SamePayloadRecentlySent() bool   { return in.samePayloadRecentlySent }
func (in CoordinationInput) Bindings() []CoordinationBinding { return slices.Clone(in.bindings) }
func (in CoordinationInput) Empty() bool {
	return len(in.recentSends) == 0 && in.pendingApprovalCount == 0 && len(in.bindings) == 0
}

func stripCoordControls(raw string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 ||
			r == 0x061C || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, raw)
}

func sanitizeCoordKind(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 32 {
		return "target"
	}
	for _, r := range raw {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return "target"
		}
	}
	return raw
}

func sanitizeCoordLabel(raw string) string {
	s := coordInternalIDRe.ReplaceAllString(textfmt.OneLine(stripCoordControls(raw)), "")
	s = strings.ReplaceAll(s, "()", "")
	s = strings.ReplaceAll(s, "（）", "") // i18n-ignore: strip empty full-width parens left after ID removal
	return textfmt.Clip(strings.TrimSpace(strings.Join(strings.Fields(s), " ")), 80)
}

func formatSendActor(identity connectorwire.OutboundIdentity, originKind connectorwire.SentOriginKind) string {
	id := string(identity)
	if id == "" {
		id = string(connectorwire.OutboundIdentityUser)
	}
	if originKind.Valid() {
		return id + ", " + string(originKind)
	}
	return id
}

func formatSendActorLocalized(identity connectorwire.OutboundIdentity, originKind connectorwire.SentOriginKind, lang i18n.Lang) string {
	actorKey := "assistant-outbound.user"
	if identity == connectorwire.OutboundIdentityBot {
		actorKey = "assistant-outbound.bot"
	}
	actor := i18n.T(lang, actorKey)
	originKey := ""
	switch originKind {
	case connectorwire.SentOriginMain:
		originKey = "assistant-outbound.coord_origin_main"
	case connectorwire.SentOriginLeader:
		originKey = "assistant-outbound.coord_origin_leader"
	case connectorwire.SentOriginInboxAgent:
		originKey = "assistant-outbound.coord_origin_inbox_agent"
	case connectorwire.SentOriginDesktop:
		originKey = "assistant-outbound.coord_origin_desktop"
	case connectorwire.SentOriginAPI:
		originKey = "assistant-outbound.coord_origin_api"
	}
	if originKey != "" {
		return actor + i18n.T(lang, "assistant-outbound.coord_actor_sep") + i18n.T(lang, originKey)
	}
	return actor
}

func formatClockInLoc(at time.Time, loc *time.Location) string {
	if at.IsZero() {
		return ""
	}
	if loc == nil {
		loc = time.UTC
	}
	return at.In(loc).Format("15:04")
}

// FormatCoordinationContext renders a bounded, read-only coordination metadata block for Inbox
// drafting and AI twin context templates. It never includes other sessions' draft bodies,
// interaction IDs, session IDs, or withdrawal controls.
func FormatCoordinationContext(in CoordinationInput, _ string, loc *time.Location) string {
	if in.Empty() {
		return ""
	}
	var lines []string
	for _, s := range in.recentSends {
		clock := formatClockInLoc(s.at, loc)
		actor := formatSendActor(s.identity, s.originKind)
		line := fmt.Sprintf("- %s sent (%s)", clock, actor)
		if clock == "" {
			line = fmt.Sprintf("- recent send (%s)", actor)
		}
		if s.samePayloadHash {
			line += " [matching payload]"
		}
		lines = append(lines, line)
	}
	if in.pendingApprovalCount > 0 {
		noun := "card"
		if in.pendingApprovalCount > 1 {
			noun = "cards"
		}
		line := fmt.Sprintf("- %d other pending outbound approval %s to this chat", in.pendingApprovalCount, noun)
		if in.samePayloadPending {
			line += " (identical payload pending)"
		}
		lines = append(lines, line)
	}
	for _, b := range in.bindings {
		if b.label != "" {
			lines = append(lines, fmt.Sprintf("- Explicit binding (%s): %s", b.targetKind, b.label))
		}
	}
	return strings.Join(lines, "\n")
}

// FormatCardCoordinationHint formats a single non-blocking coordination summary line for a
// message_send approval card (inserted outside the frozen W0 payload hash). Returns "" when
// there are no recent sends and no other pending approvals to report.
func FormatCardCoordinationHint(in CoordinationInput, lang i18n.Lang, loc *time.Location) string {
	if len(in.recentSends) == 0 && in.pendingApprovalCount == 0 {
		return ""
	}
	var parts []string
	if n := len(in.recentSends); n > 0 {
		last := in.recentSends[n-1]
		clock := formatClockInLoc(last.at, loc)
		actor := formatSendActorLocalized(last.identity, last.originKind, lang)
		var seg string
		if clock != "" {
			seg = i18n.T(lang, "assistant-outbound.coord_recent_sends", i18n.Args{"count": n, "time": clock, "actor": actor})
		} else {
			seg = i18n.T(lang, "assistant-outbound.coord_recent_sends_notime", i18n.Args{"count": n, "actor": actor})
		}
		if in.samePayloadRecentlySent {
			seg += i18n.T(lang, "assistant-outbound.coord_same_payload_sent_suffix")
		}
		parts = append(parts, seg)
	}
	if in.pendingApprovalCount > 0 {
		seg := i18n.T(lang, "assistant-outbound.coord_pending_cards", i18n.Args{"count": in.pendingApprovalCount})
		if in.samePayloadPending {
			seg += i18n.T(lang, "assistant-outbound.coord_same_payload_pending_suffix")
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return ""
	}
	return i18n.T(lang, "assistant-outbound.coord_card_prefix", i18n.Args{"details": strings.Join(parts, i18n.T(lang, "assistant-outbound.coord_list_sep"))})
}

// FormatLiveSendCardNotice formats the in-place non-push annotation attached to an already-pending
// message_send approval card when another send settles to the same scoped chat target.
func FormatLiveSendCardNotice(at time.Time, identity connectorwire.OutboundIdentity, originKind connectorwire.SentOriginKind, samePayloadHash bool, lang i18n.Lang, loc *time.Location) string {
	clock := formatClockInLoc(at, loc)
	actor := formatSendActorLocalized(identity, originKind, lang)
	var msg string
	if clock != "" {
		msg = i18n.T(lang, "assistant-outbound.coord_live_send_notice", i18n.Args{"time": clock, "actor": actor})
	} else {
		msg = i18n.T(lang, "assistant-outbound.coord_live_send_notice_notime", i18n.Args{"actor": actor})
	}
	if samePayloadHash {
		msg += i18n.T(lang, "assistant-outbound.coord_same_payload_sent_suffix")
	}
	return msg
}
