// grading_effective.go is the pure push-grading evaluation and decision projection: level
// normalization, the neutral outcome evaluator, the legacy intercept-reason adapter, notify_user
// level derivation, the wire projection and the composed attention/grading decision. It mutates no
// state and reads no clock beyond the caller-supplied now; the hub root keeps the Pusher, the
// attention mode source and the persistent intercept boundary.
package pushburst

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Neutral outcomes used by the versioned push grading evaluator. The current live boundary keeps
// its persisted intercept reasons; LegacyGradingReason is the only place that translates the two vocabularies.
const (
	OutcomeHeld     = "held"
	OutcomeSilenced = "silenced"
	OutcomeDeduped  = "deduped"
)

// Legacy intercept reasons the live delivery boundary persists. They stay byte-identical to the
// hub root's historical constants, which alias these values.
const (
	LegacyReasonP1    = "ln_p1_held"
	LegacyReasonP2    = "ln_p2_silent"
	LegacyReasonDedup = "ln_dedup_12h"
)

// AttentionSource is the attribution the decision carries when owner attention mode decides it.
const AttentionSource = "attention"

type outcome struct {
	Allow  bool
	Level  string
	Reason string
}

// GradingOutcome is one pure evaluator verdict; it aliases the unexported record so the library adds no
// exported-field record to the domain ratchet.
type GradingOutcome = outcome

// Policy is the urgency and context the pure grader reads from one alert push. It is the
// package-neutral projection of the hub root's larger pushPolicy; the root converts at the seam.
type policy struct {
	Kind              string
	Level             string
	RelatedKey        string
	Depth             string
	Track             string
	MachineID         string
	SessionID         string
	Manager           string
	Done              bool
	System            bool
	Asked             bool
	DerivedLevel      bool
	MainConv          bool
	ScheduledBriefing bool
	GateClass         assistantwire.PushGateClass
}

// Policy is the pure grader's policy projection.
type Policy = policy

// NormalizeLevel collapses any level to P0/P2 or the default P1.
func NormalizeLevel(level string) string {
	switch level {
	case assistantwire.LevelP0, assistantwire.LevelP2:
		return level
	default:
		return assistantwire.LevelP1
	}
}

// LevelFor derives the urgency of a manager notification that named no level itself, from its kind.
func LevelFor(kind, given string) string {
	if given != "" {
		return given
	}
	switch kind {
	case assistantwire.NotifyInput, assistantwire.NotifyDecide, assistantwire.NotifyReply:
		// A card or a decision: something only the owner can answer now.
		return assistantwire.LevelP0
	case assistantwire.NotifyDone:
		// A turn that finished: background news.
		return assistantwire.LevelP2
	default:
		// notify_user and the assistant's own alerts: worth knowing, not urgent.
		return assistantwire.LevelP1
	}
}

// DecisionGateHeldReason returns the held reason when push grading and owner attention modes are off
// and the push does not qualify under the default "only ring what needs the owner" gate (owner
// decisions, owner-subscribed alerts/reminders, or P0).
func DecisionGateHeldReason(p Policy) string {
	if p.System || p.Level == assistantwire.LevelP0 {
		return ""
	}
	switch p.GateClass {
	case assistantwire.PushGateDecision, assistantwire.PushGateSubscribed, assistantwire.PushGateUrgent:
		return ""
	case assistantwire.PushGateSilent:
		return assistantwire.PushHeldDecisionGate
	}
	// Empty GateClass (older manager, extension /api/v1/notify, or direct hub caller): fail closed for
	// explicit notify_user alerts without P0 while preserving cards, done/water alerts, and HTTP
	// /api/v1/notify.
	if p.Kind == assistantwire.NotifyPush && p.Asked {
		return assistantwire.PushHeldDecisionGate
	}
	return ""
}

// EvaluateGradingEffective applies the versioned effective configuration without mutating notification,
// dedup, intercept, or delivery state. Attention composition and main-conversation level derivation
// remain at the existing live and preview boundaries.
func EvaluateGradingEffective(
	now time.Time,
	cfg GradingEffective,
	policy Policy,
	lastAlert map[string]time.Time,
) GradingOutcome {
	level := NormalizeLevel(LevelFor(policy.Kind, policy.Level))
	if policy.System {
		level = assistantwire.LevelP0
	} else if policy.Done && policy.Level == "" {
		level = assistantwire.LevelP2
	}
	outcome := GradingOutcome{Allow: true, Level: level}
	if policy.System || policy.ScheduledBriefing || !cfg.Enabled {
		return outcome
	}

	action := assistantwire.PushGradingActionForLevel(WireGradingEffective(cfg), level)
	if action == assistantwire.PushGradingActionPush {
		return outcome
	}

	// Versioned level actions are policy configuration rather than the legacy ordered-rule engine.
	// A direct push still bypasses repeat suppression; configured hold and silence preserve the
	// versioned model's dedup-first outcome, which the live adapter maps to the legacy dedup reason.
	key := strings.TrimSpace(policy.RelatedKey)
	if key != "" && !slices.Contains(cfg.DedupExemptLevels, level) {
		if last, ok := lastAlert[key]; ok && now.Sub(last) < cfg.DedupWindow {
			outcome.Allow = false
			outcome.Reason = OutcomeDeduped
			return outcome
		}
	}

	outcome.Allow = false
	switch action {
	case assistantwire.PushGradingActionSilence:
		outcome.Reason = OutcomeSilenced
	default:
		// Configuration validation restricts actions to push, hold, and silence. Keep an unexpected
		// internal value fail-closed rather than delivering it.
		outcome.Reason = OutcomeHeld
	}
	return outcome
}

// LegacyGradingReason translates neutral evaluator outcomes at the current live boundary. Unknown internal
// values fail closed as a held P1 push; the versioned evaluator itself only emits the three neutral
// held outcomes above.
func LegacyGradingReason(reason string) string {
	switch reason {
	case "":
		return ""
	case OutcomeSilenced:
		return LegacyReasonP2
	case OutcomeDeduped:
		return LegacyReasonDedup
	default:
		return LegacyReasonP1
	}
}

// GradingEvaluation is the complete pure grading verdict shared between live delivery
// (applyPushGrading) and read-only preview (POST /api/v1/push/grading/preview). The alias keeps the
// record unexported-shaped so the library adds no exported-field record.
type gradingEvaluation struct {
	Allow          bool
	Hush           bool
	InputLevel     string
	EffectiveLevel string
	Reason         string // neutral ("held", "silenced", "deduped") or attention reason ("attn_*")
	LiveReason     string // persisted intercept reason (legacy adapter for neutral outcomes, or "attn_*")
	Action         string // "push", "hush", "hold", "silence"
	Source         string // "default", "base", "attention", "extension:<id>", "draft"
	DedupHit       bool
	AttentionHeld  bool
}

// GradingEvaluation is the exported name the hub root uses; it aliases the unexported record.
type GradingEvaluation = gradingEvaluation

// ApplyNotifyUserLevel derives the effective level for a NotifyPush (notify_user) alert under cfg
// when grading or attention mode is active. Level-less main-conversation alerts use
// cfg.NotifyUser.Main (default P1) and level-less non-main alerts use cfg.NotifyUser.Others (default
// P1), except server-verified owner-subscribed or one-time owner-requested alerts
// (PushGateSubscribed), which default to P0 unless cfg explicitly overrides notify_user.main /
// notify_user.others. Non-main alerts are capped to no more urgent than cfg.NotifyUser.OthersMax
// when configured.
func ApplyNotifyUserLevel(cfg GradingEffective, attnActive, isMain bool, explicitLevel, derivedLevel string, gateClass assistantwire.PushGateClass) string {
	return assistantwire.ApplyPushGradingNotifyUserLevel(WireGradingEffective(cfg), attnActive, isMain, explicitLevel, derivedLevel, gateClass)
}

// WireGradingEffective exposes only the resolved fields a manager needs to reach the same local notification verdict.
func WireGradingEffective(cfg GradingEffective) assistantwire.PushGradingEffective {
	return assistantwire.PushGradingEffective{
		Enabled: cfg.Enabled,
		Actions: assistantwire.PushGradingActions{
			P0: assistantwire.PushGradingAction(cfg.Actions.P0),
			P1: assistantwire.PushGradingAction(cfg.Actions.P1),
			P2: assistantwire.PushGradingAction(cfg.Actions.P2),
		},
		NotifyUser: assistantwire.PushGradingNotifyUser{
			Main:      cfg.NotifyUser.Main,
			Others:    cfg.NotifyUser.Others,
			OthersMax: cfg.NotifyUser.OthersMax,
		},
		By: cfg.By,
	}
}

// AllowAction projects whether an allowed verdict rings or hushes.
func AllowAction(hush bool) string {
	if hush {
		return "hush"
	}
	return "push"
}

// HoldAction projects a held reason onto the stable action vocabulary.
func HoldAction(reason string) string {
	if reason == OutcomeSilenced || reason == LegacyReasonP2 || reason == assistantwire.AttentionReasonSilent {
		return "silence"
	}
	return "hold"
}

// DecisionSource attributes one non-attention verdict to its configuration source.
func DecisionSource(cfg GradingEffective, outcome GradingOutcome) string {
	enabledBy := cfg.By["enabled"]
	if enabledBy == "" {
		enabledBy = "default"
	}
	if !cfg.Enabled {
		return enabledBy
	}
	if outcome.Reason == OutcomeDeduped {
		if by := cfg.By["dedup_window"]; by != "" && by != "default" {
			return by
		}
		return enabledBy
	}
	if by := cfg.By["actions."+outcome.Level]; by != "" && by != "default" {
		return by
	}
	return enabledBy
}

func attentionPush(policy Policy, level string) assistantwire.AttentionPush {
	track := ""
	if policy.Manager == assistantwire.AssistantID {
		track = policy.Track
	}
	return assistantwire.AttentionPush{Level: level, Depth: policy.Depth, Track: track, MachineID: policy.MachineID,
		SessionID: policy.SessionID, Done: policy.Done, System: policy.System}
}

// EvaluateGradingDecision composes hub system alerts, notify_user level derivation, active owner attention
// modes, and the pure versioned evaluator without mutating any state. baseCfg is the owner-only
// effective configuration (without an extension layer), ensuring an extension layer can never
// weaken an active owner attention mode via notify_user promotion or actions.
func EvaluateGradingDecision(
	now time.Time,
	cfg GradingEffective,
	baseCfg GradingEffective,
	attn assistantwire.Attention,
	lastAlert map[string]time.Time,
	policy Policy,
) GradingEvaluation {
	inputLevel := NormalizeLevel(LevelFor(policy.Kind, policy.Level))
	if policy.System {
		inputLevel = assistantwire.LevelP0
	} else if policy.Done && policy.Level == "" {
		inputLevel = assistantwire.LevelP2
	}

	// A scheduled briefing's first-turn notify_user or its finished push is the delivery of the
	// briefing itself: push grading, including active attention modes, must not hold or silence it.
	// The policy flag is set only when the assistant marks the notification and push grading is on,
	// so this never weakens the default decision gate.
	if policy.ScheduledBriefing {
		return GradingEvaluation{
			Allow:          true,
			InputLevel:     inputLevel,
			EffectiveLevel: inputLevel,
			Action:         "push",
			Source:         "scheduled_briefing",
		}
	}

	// Hub system alerts (pairing, computer joining) are always P0 and are never modified or held by
	// base push grading config or extension layers.
	if policy.System {
		if attn.Active() {
			v := assistantwire.DecideAttention(attn, attentionPush(policy, assistantwire.LevelP0))
			if v.Hold {
				return GradingEvaluation{
					Allow:          false,
					InputLevel:     assistantwire.LevelP0,
					EffectiveLevel: assistantwire.LevelP0,
					Reason:         v.Reason,
					LiveReason:     v.Reason,
					Action:         HoldAction(v.Reason),
					Source:         AttentionSource,
					AttentionHeld:  true,
				}
			}
			return GradingEvaluation{
				Allow:          true,
				Hush:           v.Hush,
				InputLevel:     assistantwire.LevelP0,
				EffectiveLevel: assistantwire.LevelP0,
				Action:         AllowAction(v.Hush),
				Source:         AttentionSource,
			}
		}
		src := cfg.By["enabled"]
		if src == "" {
			src = "default"
		}
		return GradingEvaluation{
			Allow:          true,
			InputLevel:     assistantwire.LevelP0,
			EffectiveLevel: assistantwire.LevelP0,
			Action:         "push",
			Source:         src,
		}
	}

	baseLevel := inputLevel
	effectiveLevel := inputLevel
	if policy.Kind == assistantwire.NotifyPush && policy.Asked {
		explicit := policy.Level
		if policy.DerivedLevel {
			explicit = ""
		}
		baseLevel = ApplyNotifyUserLevel(baseCfg, attn.Active(), policy.MainConv, explicit, inputLevel, policy.GateClass)
		effectiveLevel = ApplyNotifyUserLevel(cfg, attn.Active(), policy.MainConv, explicit, inputLevel, policy.GateClass)
	}

	// Active owner attention mode runs first and is never weakened by an extension layer (including
	// notify_user promotion).
	if attn.Active() {
		baseAttn := assistantwire.DecideAttention(attn, attentionPush(policy, baseLevel))
		if baseAttn.Hold {
			return GradingEvaluation{
				Allow:          false,
				InputLevel:     inputLevel,
				EffectiveLevel: baseLevel,
				Reason:         baseAttn.Reason,
				LiveReason:     baseAttn.Reason,
				Action:         HoldAction(baseAttn.Reason),
				Source:         AttentionSource,
				AttentionHeld:  true,
			}
		}
		effAttn := assistantwire.DecideAttention(attn, attentionPush(policy, effectiveLevel))
		if effAttn.Hold {
			src := cfg.By["notify_user.others"]
			if policy.MainConv {
				src = cfg.By["notify_user.main"]
			}
			if src == "" || src == "default" {
				src = AttentionSource
			}
			return GradingEvaluation{
				Allow:          false,
				InputLevel:     inputLevel,
				EffectiveLevel: effectiveLevel,
				Reason:         effAttn.Reason,
				LiveReason:     effAttn.Reason,
				Action:         HoldAction(effAttn.Reason),
				Source:         src,
				AttentionHeld:  true,
			}
		}
		if cfg.Enabled {
			evalPolicy := policy
			evalPolicy.Level = effectiveLevel
			outcome := EvaluateGradingEffective(now, cfg, evalPolicy, lastAlert)
			if !outcome.Allow {
				return GradingEvaluation{
					Allow:          false,
					InputLevel:     inputLevel,
					EffectiveLevel: outcome.Level,
					Reason:         outcome.Reason,
					LiveReason:     LegacyGradingReason(outcome.Reason),
					Action:         HoldAction(outcome.Reason),
					Source:         DecisionSource(cfg, outcome),
					DedupHit:       outcome.Reason == OutcomeDeduped,
				}
			}
		}
		hush := baseAttn.Hush || effAttn.Hush
		return GradingEvaluation{
			Allow:          true,
			Hush:           hush,
			InputLevel:     inputLevel,
			EffectiveLevel: effectiveLevel,
			Action:         AllowAction(hush),
			Source:         AttentionSource,
		}
	}

	if !cfg.Enabled {
		if reason := DecisionGateHeldReason(policy); reason != "" {
			return GradingEvaluation{
				Allow:          false,
				InputLevel:     inputLevel,
				EffectiveLevel: effectiveLevel,
				Reason:         reason,
				LiveReason:     reason,
				Action:         "hold",
				Source:         DecisionSource(cfg, GradingOutcome{Level: effectiveLevel}),
			}
		}
	}

	evalPolicy := policy
	evalPolicy.Level = effectiveLevel
	outcome := EvaluateGradingEffective(now, cfg, evalPolicy, lastAlert)
	if outcome.Allow {
		return GradingEvaluation{
			Allow:          true,
			InputLevel:     inputLevel,
			EffectiveLevel: outcome.Level,
			Action:         "push",
			Source:         DecisionSource(cfg, outcome),
		}
	}
	return GradingEvaluation{
		Allow:          false,
		InputLevel:     inputLevel,
		EffectiveLevel: outcome.Level,
		Reason:         outcome.Reason,
		LiveReason:     LegacyGradingReason(outcome.Reason),
		Action:         HoldAction(outcome.Reason),
		Source:         DecisionSource(cfg, outcome),
		DedupHit:       outcome.Reason == OutcomeDeduped,
	}
}
