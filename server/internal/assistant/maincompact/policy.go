// Package maincompact implements the main-conversation automatic compaction policy,
// transcript-load evaluation, relay preemption classification, and per-session
// state machine used by the Assistant manager.
//
//persona:layer application
package maincompact

import (
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/logicalrow"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	// 75% of the effective window, matching node/assistant_compaction_policy.go idleThreshold.
	RatioNum = 3
	RatioDen = 4

	// Bounds for an explicit assistant.main_auto_compact_tokens override (0 or unset uses the 75% default).
	MinTokens = 10_000
	MaxTokens = 10_000_000

	// Fallback thresholds when ContextTokens is missing or frozen across turns.
	FallbackSteps        = 160        // incremental transcript steps since last compaction
	FallbackBytes        = 512 * 1024 // 512 KiB of uncompacted item content since last compaction
	FallbackOutputTokens = 80_000     // cumulative generated output tokens since last compaction
	ItemsLimit           = 200        // bounded session.items read for fallback volume/boundary scan
	OutputHistoryMax     = 32         // recent output samples kept for compaction-boundary attribution

	// Timing guards (overridable on Book for deterministic tests).
	DefaultCooldown        = 15 * time.Minute
	DefaultFailureCooldown = 10 * time.Minute
	DefaultBusyCooldown    = time.Minute
	DefaultPendingTimeout  = 10 * time.Minute
	DefaultInputQuiet      = 5 * time.Second
	DefaultDelayedWindow   = 2 * time.Minute
	DefaultCallTimeout     = time.Minute
	DefaultProbeTimeout    = 10 * time.Second
	DefaultTurnEndDelay    = 5 * time.Second
	DefaultRelayWait       = 10 * time.Second
)

// Ref identifies a main conversation on a machine.
type Ref struct {
	machine string
	session string
}

// NewRef constructs a Ref from machine and session identifiers.
func NewRef(machine, session string) Ref {
	return Ref{machine: machine, session: session}
}

func (r Ref) Machine() string { return r.machine }
func (r Ref) Session() string { return r.session }

// Policy is the resolved settings snapshot governing automatic compaction of the
// main conversation and the direction lead conversations.
type Policy struct {
	enabled           bool
	turnEnd           bool
	overrideTokens    int
	mainCompactWindow int
	// tag names the tracked role in log lines: "main" keeps the historical prefix;
	// a direction lead logs as "leader" so its compaction is observable separately.
	tag string
}

// NewPolicy constructs a Policy from resolved assistant settings values.
func NewPolicy(enabled, turnEnd bool, overrideTokens, mainCompactWindow int) Policy {
	return Policy{
		enabled:           enabled,
		turnEnd:           turnEnd,
		overrideTokens:    overrideTokens,
		mainCompactWindow: mainCompactWindow,
		tag:               "main",
	}
}

// WithTag returns a copy tagged for log lines (for example "leader").
func (p Policy) WithTag(tag string) Policy {
	p.tag = tag
	return p
}

// LogTag returns the role label used in log lines, defaulting to "main".
func (p Policy) LogTag() string {
	if p.tag == "" {
		return "main"
	}
	return p.tag
}

func (p Policy) Enabled() bool          { return p.enabled }
func (p Policy) TurnEnd() bool          { return p.turnEnd }
func (p Policy) OverrideTokens() int    { return p.overrideTokens }
func (p Policy) MainCompactWindow() int { return p.mainCompactWindow }

// TokenThreshold returns the token count at which post-turn auto-compaction triggers for p
// given the model's reported contextWindow.
func (p Policy) TokenThreshold(contextWindow int) int {
	return TokenThreshold(p.overrideTokens, p.mainCompactWindow, contextWindow)
}

// RelayMeta summarizes the relay fields relevant to deciding whether an unattended wake
// may wait behind opt-in pre-relay main-conversation compaction.
type RelayMeta struct {
	owner                bool
	withdrawn            bool
	interject            bool
	continuation         bool
	tried                bool
	doubted              bool
	standalonePermission bool
	watchesCardWake      bool
	hasSource            bool
	tool                 string
}

// NewRelayMeta constructs a RelayMeta snapshot from a relay message.
func NewRelayMeta(owner, withdrawn, interject, continuation, tried, doubted, standalonePermission, watchesCardWake, hasSource bool, tool string) RelayMeta {
	return RelayMeta{
		owner:                owner,
		withdrawn:            withdrawn,
		interject:            interject,
		continuation:         continuation,
		tried:                tried,
		doubted:              doubted,
		standalonePermission: standalonePermission,
		watchesCardWake:      watchesCardWake,
		hasSource:            hasSource,
		tool:                 tool,
	}
}

// PreemptibleRelay reports whether meta describes an unattended wake (such as a supervision digest or
// routine task notice) that may wait behind a pre-relay main-conversation compaction when
// assistant.main_auto_compact_turn_end is enabled. Owner answers, standalone permission wakes, card wakes,
// interject decision replies, detached approval continuations, already-tried/in-doubt deliveries, and direct
// conversation_send/new calls are never preempted.
func PreemptibleRelay(meta RelayMeta, queued bool, superviseTool, noticeTool, askAnswerTool string) bool {
	if meta.owner || meta.withdrawn || meta.interject || meta.continuation ||
		meta.tried || meta.doubted ||
		meta.standalonePermission || meta.watchesCardWake || meta.tool == askAnswerTool {
		return false
	}
	if !queued && (meta.tool == "conversation_send" || meta.tool == "conversation_new") {
		return false
	}
	return meta.tool == superviseTool || meta.tool == noticeTool || meta.hasSource
}

// ValidTokens reports whether n is a valid assistant.main_auto_compact_tokens value.
func ValidTokens(n int) bool {
	return n == 0 || (n >= MinTokens && n <= MaxTokens)
}

// TokensOf returns the configured override token threshold, or 0 when unset or out of range.
func TokensOf(n *int) int {
	if n != nil && *n >= MinTokens && *n <= MaxTokens {
		return *n
	}
	return 0
}

// PlausibleContext accepts token counts up to the larger of Claude's 1M limit and the model's reported
// context window (e.g. 1,048,576 on Gemini models), rejecting gateway cumulative-input spikes.
func PlausibleContext(tokens, contextWindow int) bool {
	if tokens <= 0 {
		return false
	}
	if contextWindow > transcript.MaxContextTokens {
		return tokens <= contextWindow
	}
	return transcript.PlausibleContext(tokens, 0)
}

// TokenThreshold returns the token count at which post-turn auto-compaction triggers for the main
// conversation. An explicitly saved positive overrideTokens replaces the 75%-of-window default;
// otherwise (0 or out of range) it uses 75% of the smaller positive of contextWindow and mainCompactWindow
// (0 follows contextWindow).
func TokenThreshold(overrideTokens, mainCompactWindow, contextWindow int) int {
	if overrideTokens >= MinTokens && overrideTokens <= MaxTokens {
		return overrideTokens
	}
	effective := smallerPositive(contextWindow, mainCompactWindow)
	if effective <= 0 {
		return 0
	}
	return effective * RatioNum / RatioDen
}

func smallerPositive(a, b int) int {
	switch {
	case a > 0 && b > 0:
		return min(a, b)
	case a > 0:
		return a
	case b > 0:
		return b
	default:
		return 0
	}
}

// SessionRowIdle reports whether the session row itself is eligible and idle for main auto-compaction,
// independent of hub-side relay queues, meetings, or pending owner interactions.
func SessionRowIdle(sess proto.Session, backgroundRunning bool) bool {
	if !sess.Assistant || sess.PaneID != "" || sess.IsDeleted() || sess.Archived || sess.HiddenByDirectory() {
		return false
	}
	if sess.Starting || (sess.Status != proto.StatusIdle && sess.Status != proto.StatusDone) {
		return false
	}
	if sess.State == proto.StateWorking || sess.State == proto.StateNeedsYou || sess.PendingInteractions > 0 ||
		sess.BackgroundWorking || sess.BackgroundWaiting || backgroundRunning {
		return false
	}
	if len(sess.Queued) > 0 || logicalrow.HasPendingInput(&sess) {
		return false
	}
	if sess.Compaction != nil && sess.Compaction.State == proto.CompactionRunning {
		return false
	}
	if sess.TurnErrorKind == proto.TurnErrorUsageLimit || sess.TurnErrorKind == proto.TurnErrorUnrecoverable || sess.TurnErrorResumes {
		return false
	}
	return true
}

// RPCErrorCode extracts the structured rpc.Error code when present.
func RPCErrorCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

// IsUnsupported reports whether err indicates the node does not implement assistant.compact.
func IsUnsupported(err error, code string) bool {
	if code == "unsupported" {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "unknown method")
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
