// Package feishutier is the pure delivery-tier policy for Feishu task result cards (Feishu-PR1,
// feishu-notification-optimization-design.md section 2): it decides whether one scheduled-task
// result turn stays an immediate per-run card or joins the conversation's active 30-minute digest
// window in internal/modules/lark's keyed coalescer.
//
// The package computes only from the facts Core hands it; it imports neither the assistant root
// package nor the Lark module, so the root wiring stays a thin composition point and the policy is
// table-testable without a bot. The level vocabulary mirrors push grading classes
// (docs/server/server.md "Push grading"): P0 is the owner-must-act class (questions, decisions,
// approvals, structured failures and explicit P0 alerts), P1 is routine task results, and P2 is the
// silent class. An explicitly named level is authoritative for the derived defaults; the structured
// urgent facts Core already trusts (failure/blocked/awaits-reply) never coalesce.
//
// The TaskDigest feature ships enabled. Its immediate kill switch is the manager settings key
// SettingKey ("feishu.task_digest.enabled"): unset or unreadable means on; an explicit JSON false
// makes Classify return Immediate for every turn, so Core's dispatch is exactly the historical
// one-card-per-run Mirror path. The settings UI and the task_mirror_mode/BotFeatures configuration
// belong to Feishu-PR5.
//
//persona:layer library
package feishutier

import "context"

// SettingKey is the manager settings key of the task-digest kill switch, read through the Lark
// host's settings seam (the same store bots.feishu.state uses). A stored JSON bool is the whole
// contract: true (or absent) keeps digest routing on, false restores today's per-run cards.
const SettingKey = "feishu.task_digest.enabled"

// Push grading level names, kept as the shipped compatibility identifiers (docs/server/server.md).
const (
	// LevelP0 is the urgent class: always delivered at once and never coalesced or silenced.
	LevelP0 = "P0"
	// LevelP1 is the routine work-update class: task results coalesce into the digest window.
	LevelP1 = "P1"
	// LevelP2 is the silent class: no Feishu card in the grading contract.
	LevelP2 = "P2"
)

// SettingReader is the one settings read the kill switch needs (the assistant Store's Setting
// method, and the Lark host's settings seam). The policy package depends only on the standard
// library through this port.
type SettingReader interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
}

// Enabled reads the TaskDigest kill switch from settings. The feature ships enabled: a missing
// key, a read error or a value that is not a JSON bool leaves it on; an explicit stored false is
// the immediate kill switch that restores the historical one-card-per-run Mirror path.
func Enabled(ctx context.Context, r SettingReader) bool {
	if r == nil {
		return true // no settings store (storeless build): the feature ships on
	}
	var on bool
	ok, err := r.Setting(ctx, SettingKey, &on)
	if err != nil || !ok {
		return true
	}
	return on
}

// Decision is the delivery route the policy chooses for one task result turn. Its zero value is
// Immediate (the safe historical path); the named constructors/vars are the only values callers use.
type Decision struct{ route uint8 }

const (
	routeImmediate uint8 = iota
	routeDigest
	routeSilent
)

var (
	// Immediate sends the ordinary per-run card now: decisions, asks, P0, failures, blocked or
	// needs-reply runs, and every turn while the kill switch is off.
	Immediate = Decision{route: routeImmediate}
	// Digest coalesces a routine task result into its conversation's active keyed digest window.
	Digest = Decision{route: routeDigest}
	// Silent tiers the turn to no Feishu card (the P2/quiet class). Feishu-PR1's root wiring has
	// no new suppression branch: the pre-existing quietTaskTurn gate already runs before routing,
	// and a Silent decision otherwise falls through to the unchanged Mirror path; the quiet-hours
	// and grading integration that consumes Silent lands in Feishu-PR5.
	Silent = Decision{route: routeSilent}
)

// Coalesce reports whether the decision routes the turn through the keyed digest coalescer.
func (d Decision) Coalesce() bool { return d.route == routeDigest }

// Silent reports whether the policy tiers the turn to silence.
func (d Decision) Silent() bool { return d.route == routeSilent }

// String names the route for logs and table tests.
func (d Decision) String() string {
	switch d.route {
	case routeDigest:
		return "digest"
	case routeSilent:
		return "silent"
	default:
		return "immediate"
	}
}

// policy is the classification input assembled from Option values. All fields are unexported: the
// package's ratchet counts exported records, and Core builds the facts through the With* options.
type policy struct {
	enabled  bool
	level    string
	ask      bool
	p0       bool
	failed   bool
	blocked  bool
	awaiting bool
	routine  bool
}

// Option sets one classification fact on a policy.
type Option func(*policy)

// WithEnabled sets the TaskDigest feature switch as read from the kill-switch setting. Classify
// defaults the switch to on before applying options, so a caller that does not pass it gets the
// shipped default.
func WithEnabled(on bool) Option { return func(p *policy) { p.enabled = on } }

// WithLevel names the turn's explicit push-grading level ("P0"/"P1"/"P2", "" when unnamed). An
// explicit level is authoritative over the unnamed defaults.
func WithLevel(level string) Option { return func(p *policy) { p.level = level } }

// WithAsk marks an owner decision/question/permission/interactive card (the P0 ask class).
func WithAsk(ask bool) Option { return func(p *policy) { p.ask = ask } }

// WithP0 marks a structured or subscribed P0 alert (owner-subscribed scheduled tasks promote).
func WithP0(p0 bool) Option { return func(p *policy) { p.p0 = p0 } }

// WithFailed marks a structured failure/error turn (TurnError, failure reason or cut-off answer).
func WithFailed(failed bool) Option { return func(p *policy) { p.failed = failed } }

// WithBlocked marks a run blocked on the owner (the ⏳ state).
func WithBlocked(blocked bool) Option { return func(p *policy) { p.blocked = blocked } }

// WithAwaitingReply marks a turn awaiting the owner's reply (sess.AwaitsReply).
func WithAwaitingReply(awaiting bool) Option { return func(p *policy) { p.awaiting = awaiting } }

// WithRoutine marks whether the turn is an ordinary scheduled-task result with no structured
// urgent state. The classifier's input is a task result card by construction, so Classify
// defaults routine to true; Core passes it explicitly, and WithRoutine(false) marks a non-routine
// turn that takes the safe immediate path.
func WithRoutine(routine bool) Option { return func(p *policy) { p.routine = routine } }

// Classify tiers one task result turn. The rules are deliberately ordered so the safety contract
// holds even when inputs disagree:
//
//  1. Kill switch off → Immediate: dispatch is byte-for-byte the old per-run Mirror path.
//  2. Structured owner-action/urgent facts (ask/decision, P0, failure, blocked, awaits-reply) →
//     Immediate. These are the cards the design keeps instant (P0); a failure is never coalesced
//     or silenced even if a stale level says otherwise.
//  3. An explicit P0 level → Immediate (the documented explicit-levels-authoritative contract).
//  4. An explicit P2 level for a routine turn → Silent (push grading's silent class; consumed by
//     the later quiet/grading slice).
//  5. Routine task results — the default posture, an explicit WithRoutine(true), an unnamed level
//     or explicit P1 (and any unrecognized level) — → Digest.
//  6. A non-routine turn (WithRoutine(false)) without an urgent signal defaults to Immediate (the
//     safe historical path).
func Classify(opts ...Option) Decision {
	p := policy{enabled: true, routine: true} // the feature ships on; its input is a task result card
	for _, o := range opts {
		o(&p)
	}
	if !p.enabled {
		return Immediate
	}
	if p.ask || p.p0 || p.failed || p.blocked || p.awaiting {
		return Immediate
	}
	if p.level == LevelP0 {
		return Immediate
	}
	if p.level == LevelP2 {
		return Silent
	}
	if p.routine {
		return Digest
	}
	return Immediate
}
