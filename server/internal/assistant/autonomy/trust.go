package autonomy

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CallerContext carries server-attested identity and provenance signals for a calling session.
// All fields stay unexported so callers construct validated contexts via NewCallerContext and builders.
type CallerContext struct {
	policy                 string
	machineID              string
	sessionID              string
	unauthenticated        bool
	trustVerificationError bool
	webBundleReview        bool
	guest                  bool
	externalWatchWake      bool
	externalOrigin         bool
	externalDataTurn       bool
	isMain                 bool
	isDirectionLeader      bool
	isBackgroundSupervisor bool
	supervisedTaskTrusted  bool
	trustedSchedule        bool
	ownerConversation      bool
}

// NewCallerContext starts a fail-closed CallerContext for policy and caller (machineID, sessionID).
func NewCallerContext(policy, machineID, sessionID string) CallerContext {
	return CallerContext{
		policy:    strings.TrimSpace(policy),
		machineID: strings.TrimSpace(machineID),
		sessionID: strings.TrimSpace(sessionID),
	}
}

// WithUnauthenticated marks the caller as lacking authenticated session provenance.
func (c CallerContext) WithUnauthenticated(v bool) CallerContext {
	c.unauthenticated = v
	return c
}

// WithTrustVerificationError marks a storage or provenance lookup failure (fail-closed).
func (c CallerContext) WithTrustVerificationError(v bool) CallerContext {
	c.trustVerificationError = v
	return c
}

// WithWebBundleReview marks a web-bundle review session (never trusted for autonomous bypass).
func (c CallerContext) WithWebBundleReview(v bool) CallerContext {
	c.webBundleReview = v
	return c
}

// WithGuest marks a guest, meeting-room, bot-group, bot-handoff, or guest-cwd session.
func (c CallerContext) WithGuest(v bool) CallerContext {
	c.guest = v
	return c
}

// WithExternalWatchWake marks a turn woken by an external watch rule.
func (c CallerContext) WithExternalWatchWake(v bool) CallerContext {
	c.externalWatchWake = v
	return c
}

// WithExternalOrigin marks inbox, aside, lark-agent, extension-opened, meeting, page-routine, or outward-reader origins.
func (c CallerContext) WithExternalOrigin(v bool) CallerContext {
	c.externalOrigin = v
	return c
}

// WithExternalDataTurn marks a turn tainted by untrusted external data or external channel input.
func (c CallerContext) WithExternalDataTurn(v bool) CallerContext {
	c.externalDataTurn = v
	return c
}

// WithRoles sets the verified internal session-chain role flags.
func (c CallerContext) WithRoles(isMain, isDirectionLeader, isBackgroundSupervisor, supervisedTaskTrusted bool) CallerContext {
	c.isMain = isMain
	c.isDirectionLeader = isDirectionLeader
	c.isBackgroundSupervisor = isBackgroundSupervisor
	c.supervisedTaskTrusted = supervisedTaskTrusted
	return c
}

// WithTrustedSchedule marks the caller as the server-verified dedicated run conversation of a saved owner schedule task.
func (c CallerContext) WithTrustedSchedule(v bool) CallerContext {
	c.trustedSchedule = v
	return c
}

// WithOwnerConversation marks the caller as a server-verified ordinary conversation the owner opened in an app.
func (c CallerContext) WithOwnerConversation(v bool) CallerContext {
	c.ownerConversation = v
	return c
}

// TrustDecision is the fail-closed outcome of EvaluateCaller.
type TrustDecision struct {
	policy    string
	allowed   bool
	role      assistantwire.AutonomousCallerRole
	reason    string
	machineID string
	sessionID string
}

// Allowed reports whether the caller belongs to a trusted internal session chain under autonomous mode.
func (d TrustDecision) Allowed() bool {
	return d.allowed && settings.IsAutonomousOrchestration(d.policy)
}

// Role returns the verified internal caller role when Allowed is true.
func (d TrustDecision) Role() assistantwire.AutonomousCallerRole { return d.role }

// Reason returns the stable machine-readable explanation for allow or deny.
func (d TrustDecision) Reason() string { return d.reason }

// MachineID returns the normalized caller machine ID.
func (d TrustDecision) MachineID() string { return d.machineID }

// SessionID returns the normalized caller session ID.
func (d TrustDecision) SessionID() string { return d.sessionID }

// EvaluateCaller decides whether a caller belongs to a trusted internal session chain while
// assistant.orchestration_policy == "autonomous".
//
// Fail-closed security invariants:
//   - Only "autonomous" enables cardless bypass; "guided", "model_led", empty, and unknown values deny.
//   - Missing/unauthenticated session identity, storage read errors, web-bundle review sessions,
//     guest sessions, external-watch wake turns, external/outward origins (Inbox, Aside, Lark agent,
//     extension-opened, page routines, meetings), and external-data-tainted turns are unconditionally denied.
//   - Only explicitly verified roles are admitted, in this order: owner main conversation, standing direction
//     leader, background supervisor, supervised internal task chain, a saved owner schedule's own run
//     conversation, and an ordinary owner-opened app conversation. Every taint check above runs first, so a
//     trusted role never outweighs one.
func EvaluateCaller(c CallerContext) TrustDecision {
	if !settings.IsAutonomousOrchestration(c.policy) {
		return TrustDecision{policy: c.policy, reason: "policy_not_autonomous", machineID: c.machineID, sessionID: c.sessionID}
	}
	return EvaluateCallerTrust(c)
}
func verifyCaller(c CallerContext) TrustDecision {
	deny := func(reason string) TrustDecision {
		return TrustDecision{
			allowed:   false,
			reason:    reason,
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	}

	if c.unauthenticated || c.machineID == "" || c.sessionID == "" {
		return deny("unauthenticated_caller")
	}
	if c.trustVerificationError {
		return deny("trust_verification_unavailable")
	}
	if c.webBundleReview {
		return deny("web_bundle_review_session")
	}
	if c.guest {
		return deny("guest_session")
	}
	if c.externalWatchWake {
		return deny("external_watch_wake_turn")
	}
	if c.externalOrigin {
		return deny("external_origin_session")
	}
	if c.externalDataTurn {
		return deny("external_data_turn")
	}
	switch {
	case c.isMain:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerMain,
			reason:    "trusted_main",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	case c.isDirectionLeader:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerDirectionLeader,
			reason:    "trusted_direction_leader",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	case c.isBackgroundSupervisor:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerBackgroundSupervisor,
			reason:    "trusted_background_supervisor",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	case c.supervisedTaskTrusted:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerSupervisedTask,
			reason:    "trusted_supervised_task_chain",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	case c.trustedSchedule:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerTrustedSchedule,
			reason:    "trusted_schedule_run",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	case c.ownerConversation:
		return TrustDecision{
			allowed:   true,
			role:      assistantwire.AutonomousCallerOwnerConversation,
			reason:    "trusted_owner_conversation",
			machineID: c.machineID,
			sessionID: c.sessionID,
		}
	default:
		return deny("untrusted_caller_role")
	}
}
