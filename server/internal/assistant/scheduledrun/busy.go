package scheduledrun

import (
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/callerror"
	"github.com/nwverse/persona/server/internal/assistant/runtimebusy"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// DispatchErrorKind is the closed classification of one scheduled dispatch failure. The scheduler decides the
// recovery from the kind alone: a busy deferral is retried durably with backoff, a source that is permanently
// unavailable falls back to the task's own conversation, a confirmed pre-delivery failure follows the one-off retry
// path, and an unknown outcome is never automatically resent.
//
// It is a string alias rather than a defined primitive type: the domain ratchet's app-named-primitive count for
// this zero-baseline library package stays at zero (type aliases declare no new named primitive).
type DispatchErrorKind = string

const (
	// DispatchErrUnknown is a delivery outcome that cannot be proven (a lost RPC answer, a timeout after the write).
	// It keeps the conservative DeliveryUnknown path.
	DispatchErrUnknown DispatchErrorKind = "unknown"
	// DispatchErrBusyDefer is a confirmed undelivered busy/retirement refusal that a bounded backoff and the
	// session-idle edge can safely retry on the same occurrence.
	DispatchErrBusyDefer DispatchErrorKind = "busy_defer"
	// DispatchErrSourceUnavailable is a source conversation/machine that cannot take the run now or ever
	// (offline, no device, node outdated, conversation gone/context mismatch).
	DispatchErrSourceUnavailable DispatchErrorKind = "source_unavailable"
	// DispatchErrConfirmedFailed is a confirmed undelivered failure that is not a busy refusal (model, config or
	// parameter rejection).
	DispatchErrConfirmedFailed DispatchErrorKind = "confirmed_failed"
)

// legacyRunnerBusyText is the bare sentinel the node returned before the structured runner-slot refusal existed.
// It is produced only at the pre-launch slot guard (nothing was typed or started), so recognizing it keeps rolling
// upgrades safe: a new manager stops losing follow-ups to old nodes immediately.
const legacyRunnerBusyText = "runner conversation still running"

// busyDeferCodes are the coded refusals that mean "the conversation/runner cannot take this message now and will
// later": the target is working or compacting, an external adapter is busy, a runtime is away or handing over,
// the node is restarting, Codex refused to open a thread whose turn still holds its writer lock, or Antigravity's
// Persona tools have not finished loading yet (#30730). runtimebusy.Refusal additionally covers the Antigravity
// pool/upgrade/cold-start codes and runtime-busy codes that say delivered:"none" and retryable:true.
var busyDeferCodes = []string{
	assistantwire.CodeConversationBusy,
	"adapter_busy",
	assistantwire.CodeConversationCompacting,
	"runtime_away",
	"handover",
	"node_restarting",
	assistantwire.CodeCodexWriterBusy,
	proto.CodeAgyMCPUnavailable,
}

// IsBusyRefusal reports whether err is a confirmed-undelivered busy/retirement refusal that the scheduler may defer
// and retry on the same occurrence. It accepts the structured CodeConversationBusy contract (delivered:"none"), the
// runtime-busy codes, and the legacy node's bare "runner conversation still running" sentinel. A Codex
// active-writer refusal is read the way the conversation queue reads it (callerror.WithStartupDelivery), so an older
// node's bare "(-32600)" startup text also counts as undelivered and busy.
func IsBusyRefusal(err error) bool {
	if err == nil {
		return false
	}
	if strings.Contains(err.Error(), legacyRunnerBusyText) {
		return true
	}
	err = callerror.WithStartupDelivery(err)
	if !confirmedNotDelivered(err) {
		return false
	}
	return busyRefusalCode(err)
}

// TargetConversationBusy reports whether a busy refusal identifies the target conversation as busy. Its next idle
// list is evidence that it can take the message. For other refusals, an idle list alone gives no evidence that the
// refusal has cleared.
func TargetConversationBusy(err error) bool {
	if err == nil {
		return false
	}
	if strings.Contains(err.Error(), legacyRunnerBusyText) {
		return true
	}
	err = callerror.WithStartupDelivery(err)
	var re *rpc.Error
	if !confirmedNotDelivered(err) || !errors.As(err, &re) {
		return false
	}
	switch re.Code {
	case assistantwire.CodeConversationBusy, assistantwire.CodeConversationCompacting, assistantwire.CodeCodexWriterBusy:
		return true
	default:
		return false
	}
}

// confirmedNotDelivered reports whether err proves the write never reached the conversation: the transport marked
// the request as not sent, or the node's refusal data says delivered:"none".
func confirmedNotDelivered(err error) bool {
	if errors.Is(err, rpc.ErrNotSent) {
		return true
	}
	return callerror.Delivered(err) == "none"
}

// busyRefusalCode reports whether err carries one of the busy/retryable codes.
func busyRefusalCode(err error) bool {
	var re *rpc.Error
	if errors.As(err, &re) && re.Code != "" {
		for _, code := range busyDeferCodes {
			if re.Code == code {
				return true
			}
		}
	}
	if _, ok := runtimebusy.Refusal(err); ok {
		return true
	}
	return false
}

// ClassifyDispatchError maps a dispatch error to its closed recovery kind.
func ClassifyDispatchError(err error) DispatchErrorKind {
	switch {
	case err == nil:
		return DispatchErrUnknown
	case IsBusyRefusal(err):
		return DispatchErrBusyDefer
	case errors.Is(err, rpc.ErrNotSent) || callerror.Delivered(err) == "none":
		return DispatchErrConfirmedFailed
	default:
		return DispatchErrUnknown
	}
}

// BusyRetryDelay is the bounded ladder between busy re-probes: 10s, 15s, 30s, then 30s. After the target has been
// seen busy, an idle edge can wake the retry early and the timer covers missed edges. Otherwise the timer paces
// retries. attempt is the number of busy refusals already observed (0 selects the first delay).
func BusyRetryDelay(attempt int) time.Duration {
	switch {
	case attempt <= 0:
		return 10 * time.Second
	case attempt == 1:
		return 15 * time.Second
	default:
		return 30 * time.Second
	}
}

// BusyWaitBudget is how long one scheduled occurrence may keep deferring on a busy target before it settles
// explicitly (a one-off failure alert or a recurring skip). One-offs and daily/cron runs get the same 30m window as
// dailyCatchUp; interval tasks get their cadence clamped to [5m, 30m] so a short interval does not retry forever
// and a long one is not capped below its own period.
func BusyWaitBudget(repeat string, everyMinutes int) time.Duration {
	switch repeat {
	case "interval":
		budget := time.Duration(everyMinutes) * time.Minute
		if budget < 5*time.Minute {
			budget = 5 * time.Minute
		}
		if budget > 30*time.Minute {
			budget = 30 * time.Minute
		}
		return budget
	case "once", "daily", "cron":
		return 30 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// DispatchOnceID is the deterministic node-side idempotency key for one scheduled occurrence: the same task, due
// time and started-at always produce the same key, so a busy-defer re-probe or a transport retry never types the
// prompt twice (the node's sentLog forgets refused sends, so a delivered:"none" busy refusal is retried).
func DispatchOnceID(taskID string, due, startedAt time.Time) string {
	return "sched-" + DispatchWaitID(taskID, due, startedAt)
}
