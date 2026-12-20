package supervisepure

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// CancelledCardSuppressionTTL bounds how long a late permission or plan card from an exclusive
// cancelled worker is rejected automatically before the conversation falls back to ordinary routing.
const CancelledCardSuppressionTTL = 5 * time.Minute

// CancelledTaskReason formats a concise English reason explaining why a pending supervision card was
// automatically rejected because its task was cancelled.
func CancelledTaskReason(todoID, note string) string {
	todoID = strings.TrimSpace(todoID)
	note = textfmt.Clip(textfmt.OneLine(note), 200)
	switch {
	case todoID != "" && note != "":
		return fmt.Sprintf("Task %s was cancelled: %s", todoID, note)
	case todoID != "":
		return fmt.Sprintf("Task %s was cancelled.", todoID)
	case note != "":
		return "Task was cancelled: " + note
	default:
		return "Task was cancelled."
	}
}

func cancelSettleableKind(kind string) bool {
	switch kind {
	case proto.IxPermission, proto.IxPlan, proto.IxScreen, proto.IxQuestion, proto.IxElicitation:
		return true
	default:
		return false
	}
}

// CancelledTaskCardResolution builds the non-remembered denial or dismissal resolution for a pending
// card belonging to a cancelled task, together with whether kind is supported for auto-settlement.
func CancelledTaskCardResolution(kind, reason string) (proto.Resolution, bool) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Task was cancelled."
	}
	no := false
	switch kind {
	case proto.IxPermission:
		return proto.Resolution{Allow: &no, Message: reason, AnsweredBy: proto.AnsweredByAssistant, Reason: reason}, true
	case proto.IxPlan:
		return proto.Resolution{Approve: &no, Feedback: reason, AnsweredBy: proto.AnsweredByAssistant, Reason: reason}, true
	case proto.IxScreen, proto.IxQuestion:
		return proto.Resolution{Dismiss: true, AnsweredBy: proto.AnsweredByAssistant, Reason: reason}, true
	case proto.IxElicitation:
		return proto.Resolution{Action: "cancel", Dismiss: true, AnsweredBy: proto.AnsweredByAssistant, Reason: reason}, true
	default:
		return proto.Resolution{}, false
	}
}

// ExclusiveCancelledAgents filters active task agents down to deduplicated (machine, session) pairs
// that are neither protected conversations (main, direction/background supervisor, origin, caller)
// nor actively bound to any other open task.
func ExclusiveCancelledAgents(candidates [][2]string, protected map[string]bool, sharedWithOpenTodo map[[2]string]bool) [][2]string {
	seen := make(map[[2]string]bool, len(candidates))
	var out [][2]string
	for _, pair := range candidates {
		machine, session := strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
		if machine == "" || session == "" {
			continue
		}
		key := [2]string{machine, session}
		if seen[key] || protected[session] || sharedWithOpenTodo[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// WorkerInterruptEligible reports whether an exclusive cancelled worker session should receive a
// best-effort soft interrupt (session.interrupt) without closing or archiving its conversation (#6819).
func WorkerInterruptEligible(sess proto.Session, found, settledCard bool) bool {
	if !found || sess.Assistant || sess.Archived || sess.IsDeleted() {
		return false
	}
	if sess.Status == proto.StatusWorking || sess.Status == proto.StatusBlocked || sess.PendingInteractions > 0 {
		return true
	}
	return settledCard && sess.Status != proto.StatusOffline && sess.Status != proto.StatusInterrupted
}

// ShouldSettleCancelledCard reports whether a pending interaction belongs to cancelled todoID and
// should be auto-settled without touching private, claimed, other-task, or already owner-told cards.
func ShouldSettleCancelledCard(todoID string, exclusive map[[2]string]bool, machine, session, kind, routeTodo, routeWork string, claimed, private, routed, told bool) bool {
	if claimed || private || !cancelSettleableKind(kind) {
		return false
	}
	if todoID != "" && (routeTodo == todoID || routeWork == todoID) {
		return true
	}
	if routeTodo != "" || routeWork != "" {
		return false
	}
	if !exclusive[[2]string{machine, session}] {
		return false
	}
	if kind == proto.IxQuestion {
		return routed
	}
	return routed || !told
}

// RecentCancelledTaskCardEligible reports whether a late-arriving permission or plan card from a
// worker whose latest task was cancelled should be auto-rejected rather than routed back to its
// supervisor on the custody chain. Any owner message after cancellation clears suppression (#6819).
func RecentCancelledTaskCardEligible(cancelledTodoID string, cancelledAt, lastUserMsgAt, now time.Time, hasOpenTodo, isProtected bool, kind string, private bool) bool {
	if cancelledTodoID == "" || cancelledAt.IsZero() || hasOpenTodo || isProtected || private {
		return false
	}
	if kind != proto.IxPermission && kind != proto.IxPlan {
		return false
	}
	age := now.Sub(cancelledAt)
	if age < 0 || age > CancelledCardSuppressionTTL {
		return false
	}
	if !lastUserMsgAt.IsZero() && lastUserMsgAt.After(cancelledAt) {
		return false
	}
	return true
}

// PendingCardView holds the snapshot fields used to decide whether a pending interaction should be
// settled when a task is cancelled. Fields stay unexported to satisfy library domain rules.
type PendingCardView struct {
	id        string
	machine   string
	session   string
	kind      string
	routeTodo string
	routeWork string
	claimed   bool
	private   bool
	routed    bool
	told      bool
}

// NewPendingCardView constructs a PendingCardView for cancelled-task card settlement.
func NewPendingCardView(id, machine, session, kind, routeTodo, routeWork string, claimed, private, routed, told bool) PendingCardView {
	return PendingCardView{
		id:        id,
		machine:   machine,
		session:   session,
		kind:      kind,
		routeTodo: routeTodo,
		routeWork: routeWork,
		claimed:   claimed,
		private:   private,
		routed:    routed,
		told:      told,
	}
}

// SettleCancelledTask settles pending supervision cards scoped to a cancelled task and then sends a
// best-effort soft interrupt to each exclusive still-active worker without closing its conversation.
func SettleCancelledTask(
	ctx context.Context,
	todoID, note string,
	candidates [][2]string,
	protected map[string]bool,
	sharedWithOpenTodo map[[2]string]bool,
	pending []PendingCardView,
	resolve func(id string, res proto.Resolution) bool,
	listSessions func(context.Context, string) ([]proto.Session, error),
	interrupt func(context.Context, string, string) error,
	logf func(string, ...any),
) (settledCards int, interrupted int) {
	exclusive := ExclusiveCancelledAgents(candidates, protected, sharedWithOpenTodo)
	exclusiveSet := make(map[[2]string]bool, len(exclusive))
	for _, pair := range exclusive {
		exclusiveSet[pair] = true
	}
	reason := CancelledTaskReason(todoID, note)
	settledSessions := make(map[[2]string]bool)
	if resolve != nil {
		for _, c := range pending {
			if !ShouldSettleCancelledCard(todoID, exclusiveSet, c.machine, c.session, c.kind, c.routeTodo, c.routeWork, c.claimed, c.private, c.routed, c.told) {
				continue
			}
			res, ok := CancelledTaskCardResolution(c.kind, reason)
			if !ok {
				continue
			}
			if !resolve(c.id, res) {
				continue
			}
			settledCards++
			if c.machine != "" && c.session != "" {
				settledSessions[[2]string{c.machine, c.session}] = true
			}
		}
	}
	if len(exclusive) == 0 || listSessions == nil || interrupt == nil {
		return settledCards, interrupted
	}
	byMachine := make(map[string]map[string]proto.Session)
	for _, pair := range exclusive {
		machine, session := pair[0], pair[1]
		sessions, loaded := byMachine[machine]
		if !loaded {
			sessions = make(map[string]proto.Session)
			rows, err := listSessions(ctx, machine)
			if err != nil {
				if logf != nil {
					logf("task %s: list sessions on %s for cancel interrupt: %v", todoID, machine, err)
				}
			} else {
				for _, row := range rows {
					sessions[row.SessionID] = row
				}
			}
			byMachine[machine] = sessions
		}
		sess, found := sessions[session]
		if !WorkerInterruptEligible(sess, found, settledSessions[pair]) {
			continue
		}
		if err := interrupt(ctx, machine, session); err != nil {
			if logf != nil {
				logf("task %s: soft interrupt %s/%s on cancel: %v", todoID, machine, session, err)
			}
			continue
		}
		interrupted++
	}
	return settledCards, interrupted
}
