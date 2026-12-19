// Package leaderdown tells the main conversation when a direction lead's launcher hits a usage limit, model route or
// gateway failure and no backup launcher can take the conversation (#33594). The root assistant package wires the
// Notifier to its supervision signal pipeline through Host; the component owns the reason set, dedup key, localized
// wording and the rendered entry. It has no dependency on the root package, so the root package only keeps thin wiring.
//
//persona:layer library
package leaderdown

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/limitwait"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// LimitOfTurn is a session's latest turn error decorated with what it says of a usage limit. It is the classification
// the root fallback path and this component share; moving it here keeps the failure vocabulary in one place.
func LimitOfTurn(sess proto.Session) proto.Session {
	out := proto.Session{TurnErrorResetsAt: sess.TurnErrorResetsAt, UpdatedAt: sess.UpdatedAt}
	out.TurnError, out.TurnErrorKind = models.LatestTurnError(sess)
	limitwait.DecorateLimit(&out)
	return out
}

// Kind is the supervision signal kind shared with the root package's routing.
const Kind = "leader_down"

// Report values carried in superviseSignal.Report.
const (
	ReportDown     = "down"
	ReportSwitched = "switched"
)

// Reasons explain why a backup switch did not start. They are plain strings: the assistant root's named-primitive
// baseline forbids adding named primitive types there, and this package keeps its own vocabulary.
const (
	ReasonOff        = "off"         // backup launchers are disabled by policy/setting
	ReasonNoTarget   = "no_target"   // the chain has no launcher that can take the conversation
	ReasonBlocked    = "blocked"     // the switch guard or planner refused this stretch
	ReasonShortReset = "short_reset" // the quota resets sooner than the minimum wait: waited out, no notice
)

// Skip reason codes are the stable vocabulary behind a skipped backup candidate. The raw internal reason never reaches
// the owner-facing sentence; each code is rendered through its own catalog key.
const (
	SkipUsageLimit  = "usage_limit"
	SkipGateway     = "gateway"
	SkipCapacity    = "capacity"
	SkipPolicy      = "policy"
	SkipUnavailable = "unavailable"
	SkipOther       = "other"
)

// Skip is one backup launcher the fallback chain passed over. Fields stay unexported (like Event/Info) so the
// library component adds no exported-field record to the domain-layer ratchet.
type Skip struct {
	launcher string
	code     string
}

// NewSkip builds a Skip.
func NewSkip(launcher, code string) Skip { return Skip{launcher: launcher, code: code} }

// Launcher is the skipped launcher name.
func (s Skip) Launcher() string { return s.launcher }

// Code is the stable localization code.
func (s Skip) Code() string { return s.code }

// ClassifyReason maps a resolver/health reason string (the internal vocabulary of launcher health and capacity
// cooldowns) to a stable localization code. Unknown text becomes SkipOther so no raw English ever reaches the user.
func ClassifyReason(raw string) string {
	s := strings.ToLower(raw)
	switch {
	case strings.Contains(s, "usage_limit") || strings.Contains(s, "usage limit") || strings.Contains(s, "quota") || strings.Contains(s, "429"):
		return SkipUsageLimit
	case strings.Contains(s, "capacity_cooldown") || strings.Contains(s, "cooldown"):
		return SkipCapacity
	case strings.Contains(s, "supervision policy") || strings.Contains(s, "policy"):
		return SkipPolicy
	case strings.Contains(s, "503") || strings.Contains(s, "gateway") || strings.Contains(s, "upstream") || strings.Contains(s, "timeout") || strings.Contains(s, "model_route") || strings.Contains(s, "route"):
		return SkipGateway
	case strings.Contains(s, "unavailable") || strings.Contains(s, "unusable") || strings.Contains(s, "failing") || strings.Contains(s, "offline") || strings.Contains(s, "refused"):
		return SkipUnavailable
	default:
		return SkipOther
	}
}

// Skips converts structured convswitch candidate skips into component skips with classified codes.
func Skips(from []convswitch.CandidateSkip) []Skip {
	out := make([]Skip, 0, len(from))
	for _, c := range from {
		out = append(out, NewSkip(c.Launcher(), ClassifyReason(c.Reason())))
	}
	return out
}

// Event is the direction-level notice the root turns into a superviseSignal. Its fields stay unexported so the
// component adds no exported-field record to the domain ratchet; the root reads them through accessors.
type Event struct {
	report    string
	to        string
	raisedBy  string
	spaceSlug string
	machine   string
	session   string
	launcher  string
	key       string
	detail    string
	at        time.Time
}

// NewEvent builds an Event.
func NewEvent(report, to, raisedBy, spaceSlug, machine, session, launcher, key, detail string, at time.Time) Event {
	return Event{report: report, to: to, raisedBy: raisedBy, spaceSlug: spaceSlug, machine: machine,
		session: session, launcher: launcher, key: key, detail: detail, at: at}
}

// Report returns down or switched.
func (e Event) Report() string { return e.report }

// To returns the destination conversation.
func (e Event) To() string { return e.to }

// RaisedBy returns the leader conversation.
func (e Event) RaisedBy() string { return e.raisedBy }

// SpaceSlug returns the leader's space, when it has one.
func (e Event) SpaceSlug() string { return e.spaceSlug }

// Machine returns the leader's machine.
func (e Event) Machine() string { return e.machine }

// Session returns the leader conversation id.
func (e Event) Session() string { return e.session }

// Launcher returns the launcher involved.
func (e Event) Launcher() string { return e.launcher }

// Key returns the dedup stretch key.
func (e Event) Key() string { return e.key }

// Detail returns the localized line.
func (e Event) Detail() string { return e.detail }

// At returns when the event was raised.
func (e Event) At() time.Time { return e.at }

// Info is the root-provided context for one leader conversation.
type Info struct {
	leader    bool
	main      string
	lang      i18n.Lang
	name      string
	spaceSlug string
	private   bool
}

// NewInfo builds Info.
func NewInfo(leader bool, main string, lang i18n.Lang, name, spaceSlug string, private bool) Info {
	return Info{leader: leader, main: main, lang: lang, name: name, spaceSlug: spaceSlug, private: private}
}

// Leader reports whether the conversation is a direction leader.
func (i Info) Leader() bool { return i.leader }

// Main returns the main conversation id.
func (i Info) Main() string { return i.main }

// Lang returns the owner language.
func (i Info) Lang() i18n.Lang { return i.lang }

// Name returns the direction display name.
func (i Info) Name() string { return i.name }

// SpaceSlug returns the leader's space slug.
func (i Info) SpaceSlug() string { return i.spaceSlug }

// Private reports a private space whose name/detail must be hidden.
func (i Info) Private() bool { return i.private }

// Host is what the component needs from the root assistant Service. The root adapter is a thin set of methods on
// *Service; the component never imports the root package.
type Host interface {
	// LDInfo resolves the leader role, main conversation, language, display name and privacy of sid.
	LDInfo(ctx context.Context, machine, sid string) Info
	// LDEmit records the event through the root supervision pipeline (dedup, digest batching, delivery).
	LDEmit(ctx context.Context, ev Event)
}

// Notifier builds and emits leader-down events through Host.
type Notifier struct {
	h Host
}

// New creates a Notifier bound to h.
func New(h Host) *Notifier { return &Notifier{h: h} }

// Stamp names the failed stretch for a quota that reports a reset: the reset time. A later reset is a new key and may
// be told again. Failures without a reset (gateway/model-route outages) are keyed by category instead (see
// CategoryKey), so every failed turn of one continuous outage shares a key.
func Stamp(resetsAt, failedAt, updatedAt time.Time) time.Time {
	if !resetsAt.IsZero() {
		return resetsAt.UTC()
	}
	if !failedAt.IsZero() {
		return failedAt.UTC()
	}
	return updatedAt.UTC()
}

// Key is the per-reset-stretch dedup key (the reset anchors the stretch); ID is the per-leader gather slot the root uses.
func Key(session string, stamp time.Time) string {
	return Kind + "@" + session + "@" + stamp.Format(time.RFC3339Nano)
}

// CategoryKey is the stable key for a reset-less outage: direction plus failure category. Every turn of the same
// outage produces the same key; recovery (or a later reset-bearing failure) re-arms it.
func CategoryKey(session, category string) string {
	return Kind + "@" + session + "@" + category
}

// Category names the failure class used by the stable key.
func Category(row proto.Session) string {
	if LimitOfTurn(row).TurnErrorKind == proto.TurnErrorUsageLimit {
		return SkipUsageLimit
	}
	return SkipGateway
}

// StretchKey picks the stable key for one failure: the reset when the turn reported one, otherwise the category.
func StretchKey(session string, row proto.Session, resetsAt time.Time) string {
	if !resetsAt.IsZero() {
		return Key(session, resetsAt)
	}
	return CategoryKey(session, Category(row))
}

// ID is the root signal slot for one leader conversation (direction-level signals have no to-do).
func ID(machine, session string) string {
	return Kind + "@" + machine + "/" + session
}

// SwitchedKey identifies one successful switch batch.
func SwitchedKey(batchID string) string { return "switched@" + batchID }

// causeText is the short localized cause phrase. isLimit is the turn's classified error kind.
func causeText(l i18n.Lang, isLimit bool) string {
	if isLimit {
		return i18n.T(l, "assistant-reports.leader_down_cause_limit")
	}
	return i18n.T(l, "assistant-reports.leader_down_cause_gateway")
}

// SkipsText renders the structured skipped candidates in the owner's language, one clause each. It never includes
// the internal reason strings: each code maps to a catalog phrase.
func SkipsText(l i18n.Lang, skips []Skip) string {
	clauses := make([]string, 0, len(skips))
	for _, sk := range skips {
		code := sk.Code()
		if code == "" {
			code = SkipOther
		}
		launcher := sk.Launcher()
		if strings.TrimSpace(launcher) == "" {
			launcher = i18n.T(l, "assistant-reports.leader_down_backup_subject")
		}
		clauses = append(clauses, i18n.T(l, "assistant-reports.leader_down_skip_"+code,
			i18n.Args{"launcher": launcher}))
	}
	if len(clauses) == 0 {
		clauses = append(clauses, i18n.T(l, "assistant-reports.leader_down_skip_"+SkipOther,
			i18n.Args{"launcher": i18n.T(l, "assistant-reports.leader_down_backup_subject")}))
	}
	return strings.Join(clauses, i18n.T(l, "assistant-reports.leader_down_list_sep"))
}

// Text renders the one-line main-conversation notice for reason. The leader name is deliberately not embedded: the
// digest entry title already names the direction, and an unnamed rig/real row falls back to its session id, which
// must not appear in the localized sentence. reasonDetail is already localized (see SkipsText); it is clipped only.
func Text(l i18n.Lang, reason, leader, launcher, cause, reasonDetail, reset string) string {
	args := i18n.Args{"leader": leader, "launcher": launcher, "cause": cause, "reset": reset}
	switch reason {
	case ReasonOff:
		return i18n.T(l, "assistant-reports.leader_down_off", args)
	case ReasonBlocked:
		args["detail"] = clipOneLine(reasonDetail, 200)
		return i18n.T(l, "assistant-reports.leader_down_blocked", args)
	default: // ReasonNoTarget
		args["detail"] = clipOneLine(reasonDetail, 200)
		return i18n.T(l, "assistant-reports.leader_down_no_target", args)
	}
}

// detailFromRaw turns a legacy/free-form resolver detail into localized skip clauses without echoing the raw text.
func detailFromRaw(l i18n.Lang, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// The convswitch aggregate shape is "no eligible launcher (launcher: reason; ...)". Parse the parenthesized
	// candidate list when present; otherwise classify the whole string as one unnamed candidate.
	inner := raw
	if i := strings.Index(raw, "("); i >= 0 && strings.HasSuffix(strings.TrimSpace(raw), ")") {
		inner = raw[i+1 : len(raw)-1]
	}
	var skips []Skip
	for _, part := range strings.Split(inner, ";") {
		part = strings.TrimSpace(part)
		if part == "" || strings.Contains(part, "none listed") {
			continue
		}
		launcher, reason, ok := strings.Cut(part, ":")
		if !ok {
			skips = append(skips, Skip{code: ClassifyReason(part)})
			continue
		}
		skips = append(skips, Skip{launcher: strings.TrimSpace(launcher), code: ClassifyReason(reason)})
	}
	if len(skips) == 0 {
		return SkipsText(l, []Skip{{code: SkipOther}})
	}
	return SkipsText(l, skips)
}

// emit builds and sends the down event for one resolved notice. All trigger entry points converge here so the key,
// wording and routing stay identical.
func (n *Notifier) emit(ctx context.Context, info Info, machine, sid string, row proto.Session,
	resetsAt time.Time, reason, detail string,
) {
	launcher := firstNonEmpty(row.Launcher, "unknown")
	cause := causeText(info.Lang(), LimitOfTurn(row).TurnErrorKind == proto.TurnErrorUsageLimit)
	reset := ""
	if !resetsAt.IsZero() {
		reset = i18n.T(info.Lang(), "assistant-reports.leader_down_reset",
			i18n.Args{"time": resetsAt.UTC().Format("2006-01-02 15:04")})
	}
	sentence := Text(info.Lang(), reason, info.Name(), launcher, cause, detail, reset)
	n.h.LDEmit(ctx, NewEvent(ReportDown, info.Main(), sid, info.SpaceSlug(),
		machine, sid, row.Launcher, StretchKey(sid, row, resetsAt), clipOneLine(sentence, 300), time.Now()))
}

// Started records that a qualifying failure did not start a backup switch. ReasonShortReset is the original wait
// behaviour and says nothing; only a direction lead is told. reasonDetail is free-form internal text and is classified
// into localized clauses, never echoed.
func (n *Notifier) Started(ctx context.Context, machine, sid string, row proto.Session,
	resetsAt, failedAt time.Time, reason, reasonDetail string,
) {
	if reason == ReasonShortReset {
		return
	}
	info := n.h.LDInfo(ctx, machine, sid)
	if !info.Leader() || info.Main() == "" {
		return
	}
	detail := detailFromRaw(info.Lang(), reasonDetail)
	n.emit(ctx, info, machine, sid, row, resetsAt, reason, detail)
}

// StartedSkips is the structured form of Started: the root passes the candidates the fallback chain skipped.
func (n *Notifier) StartedSkips(ctx context.Context, machine, sid string, row proto.Session,
	resetsAt time.Time, reason string, skips []Skip,
) {
	if reason == ReasonShortReset {
		return
	}
	info := n.h.LDInfo(ctx, machine, sid)
	if !info.Leader() || info.Main() == "" {
		return
	}
	n.emit(ctx, info, machine, sid, row, resetsAt, reason, SkipsText(info.Lang(), skips))
}

// Blocked handles a non-empty LimitFallbackBlocked result. A switch still queued/running stays silent. A refused backup
// (the queued switch was rejected before it ran) is the "primary and backup both unavailable" case the main
// conversation must learn about. A completed switch onto a backup that later fails is deliberately silent for now:
// without a reliable failed-turn identity the hub cannot tell the backup's own new failure from a repeated settlement
// of the old one, so that notice is paused until the node reports a failure record id (#33594).
func (n *Notifier) Blocked(ctx context.Context, machine, sid string, row proto.Session,
	fb convswitch.ConversationSwitchFallback, _ convswitch.ConversationSwitchBatch, item convswitch.ConversationSwitchItem,
) {
	info := n.h.LDInfo(ctx, machine, sid)
	if !info.Leader() || info.Main() == "" {
		return
	}
	switch item.Outcome {
	case convswitch.Refused:
		skips := []Skip{{launcher: firstNonEmpty(item.Target.Launcher, item.Before.Launcher), code: ClassifyReason(item.Reason)}}
		n.emit(ctx, info, machine, sid, row, fb.ResetsAt, ReasonBlocked, SkipsText(info.Lang(), skips))
	case convswitch.Switched:
		// Backup-also-down notice paused: the failure record identity is not on Session yet (#33594 follow-up).
		return
	}
	// Queued/Switching/Ready: the switch is still in flight, so no down line yet.
}

// Switched records that a direction lead moved to a backup launcher. It is routine (the ordinary digest merge),
// never an immediate wake or phone push.
func (n *Notifier) Switched(ctx context.Context, machine, sid string, row proto.Session,
	currentLauncher, launcher string, restoreAt time.Time, batchID string,
) {
	if batchID == "" {
		return
	}
	info := n.h.LDInfo(ctx, machine, sid)
	if !info.Leader() || info.Main() == "" {
		return
	}
	from := firstNonEmpty(currentLauncher, row.Launcher, "unknown")
	detail := i18n.T(info.Lang(), "assistant-reports.leader_down_switched", i18n.Args{
		"leader": info.Name(), "from": from, "launcher": launcher,
		"time": restoreAt.UTC().Format(time.RFC3339),
	})
	n.h.LDEmit(ctx, NewEvent(ReportSwitched, info.Main(), sid, info.SpaceSlug(),
		machine, sid, launcher, SwitchedKey(batchID), clipOneLine(detail, 300), time.Now()))
}

// Entry renders the direction-level digest entry. A private space leader gives only the kind, like leader_stuck.
func Entry(ev Event, info Info, privateTitle string) prompts.SuperviseEntry {
	title := info.Name()
	detail := ev.Detail()
	machine, session := ev.Machine(), ev.Session()
	if info.Private() {
		// A private-space leader is kind-only, matching leader_stuck: the shared digest template appends the machine
		// and session id from these fields, so clear both rather than leaking the direction conversation id.
		title = privateTitle
		detail = Kind
		machine, session = "", ""
	}
	return prompts.SuperviseEntry{
		Kind: Kind, Report: ev.Report(), Title: title, Detail: detail,
		Machine: machine, Session: session,
	}
}

// ActiveSwitchReason is the LimitFallbackBlocked reason for a batch already moving this conversation: the switched
// notice covers it, so a down line would contradict it.
func ActiveSwitchReason(why string) bool { return strings.HasPrefix(why, "already on a backup") }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// clipOneLine collapses whitespace to one line and bounds the length in runes, matching the root's display clipping.
func clipOneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if n <= 0 || len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
