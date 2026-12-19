package assistant

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agentwait"
	"github.com/nwverse/persona/server/internal/proto"
)

var agentSendOfflineGrace = 2 * time.Minute
var agentSendWaitTTL = 6 * time.Hour

type agentSendWaitKey struct {
	Supervisor string
	TodoID     string
}

type agentSendHandledKey struct {
	Supervisor string
	Ref        SessionRef
}

type agentSendRetractedKey struct {
	ID  string
	Key string
}

type agentSendWaitTracker struct {
	mu                  sync.Mutex
	epoch               uint64
	batches             map[agentSendWaitKey]*agentSendWaitBatch
	handledAt           map[agentSendHandledKey]time.Time
	todoHandledAt       map[agentSendWaitKey]time.Time
	retracted           map[agentSendRetractedKey]time.Time
	pendingRetractTodos map[string]time.Time
}

type agentSendWaitBatch struct {
	targets    map[SessionRef]*agentSendWaitTarget
	lastSentAt time.Time
	epoch      uint64
	// Keep the settled targets while the wake can still be retracted and expanded by another send.
	wakeKey string
}

type agentSendWaitTarget struct {
	sentAt            time.Time
	inputID           string
	baselineRev       int64
	baselineUpdatedAt time.Time
	label             string
	sawWorking        bool
	settled           bool
	settledAt         time.Time
	outcome           string
}

// agentWaitPoll is how often the inline wait of agent_send, agent_start and task_plan (agentwait.Wait) reads the
// agent; tests shorten it. agentWaitResult is the wait's outcome under the name agent_send_wake_test.go uses.
var agentWaitPoll = agentwait.PollInterval

type agentWaitResult = agentwait.Result

func fixedWaitTarget(machine, session string) agentwait.Target {
	return func(context.Context) (string, string, error) { return machine, session, nil }
}

func (s *Service) waitAgentReply(ctx context.Context, receipt, inputID string, wait time.Duration, target agentwait.Target) string {
	text, _ := s.waitAgentReplyWithOutcome(ctx, receipt, inputID, wait, target)
	return text
}

func (s *Service) waitAgentReplyWithOutcome(ctx context.Context, receipt, inputID string, wait time.Duration, target agentwait.Target) (string, *agentwait.Result) {
	return agentwait.Wait(ctx, s, receipt, inputID, wait, agentWaitPoll, target, questionSummary)
}

func shouldTrackAgentSendWake(text string, attachments int, obs *agentwait.Result) bool {
	if attachments == 0 && exitText(text) {
		return false
	}
	return obs == nil || obs.State == "" || obs.State == "timeout" || obs.State == "unavailable"
}

func (w *agentSendWaitTracker) nextEpochLocked() uint64 {
	w.epoch++
	return w.epoch
}

func (w *agentSendWaitTracker) markRetractedLocked(g superviseSignal, at time.Time) {
	if g.Kind != sigAgentSendReplies || g.Key == "" {
		return
	}
	if w.retracted == nil {
		w.retracted = make(map[agentSendRetractedKey]time.Time)
	}
	if at.IsZero() {
		at = time.Now()
	}
	w.retracted[agentSendRetractedKey{ID: g.id(), Key: g.Key}] = at
}

func (w *agentSendWaitTracker) isRetractedLocked(g superviseSignal) bool {
	if g.Kind != sigAgentSendReplies || g.Key == "" || len(w.retracted) == 0 {
		return false
	}
	_, ok := w.retracted[agentSendRetractedKey{ID: g.id(), Key: g.Key}]
	return ok
}

func (w *agentSendWaitTracker) recordHandledLocked(supervisor string, ref SessionRef, at time.Time) {
	if supervisor == "" || ref.MachineID == "" || ref.SessionID == "" {
		return
	}
	if w.handledAt == nil {
		w.handledAt = make(map[agentSendHandledKey]time.Time)
	}
	key := agentSendHandledKey{Supervisor: supervisor, Ref: ref}
	if prev, ok := w.handledAt[key]; !ok || at.After(prev) {
		w.handledAt[key] = at
	}
}

func (w *agentSendWaitTracker) recordTodoHandledLocked(supervisor, todoID string, at time.Time) {
	if todoID == "" {
		return
	}
	if w.todoHandledAt == nil {
		w.todoHandledAt = make(map[agentSendWaitKey]time.Time)
	}
	key := agentSendWaitKey{Supervisor: supervisor, TodoID: todoID}
	if prev, ok := w.todoHandledAt[key]; !ok || at.After(prev) {
		w.todoHandledAt[key] = at
	}
}

func (w *agentSendWaitTracker) isTodoHandledLocked(g superviseSignal) bool {
	if g.Todo == "" || len(w.todoHandledAt) == 0 {
		return false
	}
	if at, ok := w.todoHandledAt[agentSendWaitKey{Supervisor: "", TodoID: g.Todo}]; ok && !at.Before(g.At) {
		return true
	}
	if g.To != "" {
		if at, ok := w.todoHandledAt[agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}]; ok && !at.Before(g.At) {
			return true
		}
	}
	return false
}

func (w *agentSendWaitTracker) targetHandledLocked(supervisor string, signalAt time.Time, t agentSendWakeTarget) bool {
	if supervisor == "" || len(w.handledAt) == 0 {
		return false
	}
	at, ok := w.handledAt[agentSendHandledKey{
		Supervisor: supervisor,
		Ref:        SessionRef{MachineID: t.MachineID, SessionID: t.SessionID},
	}]
	if !ok {
		return false
	}
	if !t.SentAt.IsZero() && at.Before(t.SentAt) {
		return false
	}
	settled := t.SettledAt
	if settled.IsZero() {
		settled = signalAt
	}
	return !at.Before(settled)
}

func (w *agentSendWaitTracker) unreadTargetsLocked(supervisor string, signalAt time.Time, targets []agentSendWakeTarget) []agentSendWakeTarget {
	unread := make([]agentSendWakeTarget, 0, len(targets))
	for _, t := range targets {
		if !w.targetHandledLocked(supervisor, signalAt, t) {
			unread = append(unread, t)
		}
	}
	return unread
}

func (w *agentSendWaitTracker) allRefsHandledLocked(supervisor string, signalAt time.Time, refs []SessionRef) bool {
	if supervisor == "" || len(refs) == 0 || len(w.handledAt) == 0 {
		return false
	}
	for _, ref := range refs {
		at, ok := w.handledAt[agentSendHandledKey{Supervisor: supervisor, Ref: ref}]
		if !ok || at.Before(signalAt) {
			return false
		}
	}
	return true
}

func (s *Service) trackAgentSendReplyWait(ctx context.Context, self, machine string, pre proto.Session, sentAt time.Time, inputIDs ...string) {
	inputID := ""
	if len(inputIDs) > 0 {
		inputID = inputIDs[0]
	}
	key := agentSendWaitKey{Supervisor: self}
	if t, ok := s.taskOf(ctx, machine, pre.SessionID); ok {
		owner := t.Origin
		if t.Supervision != nil {
			owner = s.effectiveSupervisor(ctx, s.settings(ctx), t)
		}
		if owner == self {
			key.TodoID = t.ID
		}
	}
	ref := SessionRef{MachineID: machine, SessionID: pre.SessionID}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	w.prune(sentAt)
	if w.batches == nil {
		w.batches = make(map[agentSendWaitKey]*agentSendWaitBatch)
	}
	batch := w.batches[key]
	if batch == nil {
		batch = &agentSendWaitBatch{targets: make(map[SessionRef]*agentSendWaitTarget)}
		w.batches[key] = batch
	}
	if target := batch.targets[ref]; target != nil && sentAt.Before(target.sentAt) {
		w.mu.Unlock()
		return // an older concurrent send finished its call after the newer send registered
	}
	oldWakeKey := batch.wakeKey
	if oldWakeKey != "" {
		w.markRetractedLocked(superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: self, Key: oldWakeKey}, sentAt)
	}
	batch.epoch, batch.wakeKey = w.nextEpochLocked(), ""
	if sentAt.After(batch.lastSentAt) {
		batch.lastSentAt = sentAt
	}
	batch.targets[ref] = &agentSendWaitTarget{
		sentAt: sentAt, inputID: inputID, baselineRev: pre.Rev, baselineUpdatedAt: pre.UpdatedAt, label: agentLabel(pre),
	}
	w.mu.Unlock()
	s.retractSuperviseSignal(superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: self, Key: oldWakeKey})
}

func (t *agentSendWaitTarget) settle(outcome string, now time.Time) {
	t.settled, t.outcome, t.settledAt = true, outcome, now
}

func agentSendTurnOutcome(sess proto.Session) string {
	if err, kind := latestTurnError(sess); err != "" || kind != "" {
		return "interrupted"
	}
	return "replied"
}

func formatAgentSendTargetDetail(t agentSendWakeTarget) string {
	return fmt.Sprintf("%s (%s/%s): %s", clip(oneLine(t.Label), 80), t.MachineID, t.SessionID, t.Outcome)
}

func formatAgentSendTargets(targets []agentSendWakeTarget) (detail string, incomplete bool, at time.Time, sorted []agentSendWakeTarget) {
	sorted = slices.Clone(targets)
	slices.SortFunc(sorted, func(a, b agentSendWakeTarget) int {
		if d := cmp.Compare(formatAgentSendTargetDetail(a), formatAgentSendTargetDetail(b)); d != 0 {
			return d
		}
		if d := cmp.Compare(a.MachineID, b.MachineID); d != 0 {
			return d
		}
		return cmp.Compare(a.SessionID, b.SessionID)
	})
	details := make([]string, 0, len(sorted))
	for _, t := range sorted {
		if t.SettledAt.After(at) {
			at = t.SettledAt
		}
		incomplete = incomplete || t.Outcome != "replied"
		details = append(details, formatAgentSendTargetDetail(t))
	}
	return strings.Join(details, "; "), incomplete, at, sorted
}

func (b *agentSendWaitBatch) completedSignal(key agentSendWaitKey) (superviseSignal, bool) {
	if b.wakeKey != "" || len(b.targets) == 0 {
		return superviseSignal{}, false
	}
	for _, target := range b.targets {
		if !target.settled {
			return superviseSignal{}, false
		}
	}
	targets := make([]agentSendWakeTarget, 0, len(b.targets))
	for ref, target := range b.targets {
		targets = append(targets, agentSendWakeTarget{
			MachineID: ref.MachineID,
			SessionID: ref.SessionID,
			Label:     target.label,
			Outcome:   target.outcome,
			SentAt:    target.sentAt,
			SettledAt: target.settledAt,
		})
	}
	detail, incomplete, at, sorted := formatAgentSendTargets(targets)
	b.wakeKey = fmt.Sprintf("%d@%d", b.lastSentAt.UnixNano(), b.epoch)
	return superviseSignal{
		Todo: key.TodoID, To: key.Supervisor, Kind: sigAgentSendReplies, At: at,
		Key: b.wakeKey, Detail: detail, AgentSendIncomplete: incomplete, AgentSendTargets: sorted, agentSendTracked: true,
	}, true
}

func (s *Service) noteAgentSendReplyObserved(machine string, sess proto.Session, now time.Time) {
	ref := SessionRef{MachineID: machine, SessionID: sess.SessionID}
	w := &s.tasks.agentSendWaits
	var wakes []superviseSignal
	w.mu.Lock()
	w.prune(now)
	for key, batch := range w.batches {
		target := batch.targets[ref]
		if target == nil || target.settled || now.Before(target.sentAt) {
			continue
		}
		outcome := agentSendTurnOutcome(sess)
		if agentSendNeedsYou(&sess) {
			outcome = "needs_you"
		}
		target.settle(outcome, now)
		if g, ok := batch.completedSignal(key); ok {
			wakes = append(wakes, g)
		}
	}
	w.mu.Unlock()
	for _, g := range wakes {
		s.signal(g)
	}
}

func agentSendNeedsYou(sess *proto.Session) bool {
	return sess.Status == proto.StatusBlocked || sess.State == proto.StateNeedsYou || sess.PendingInteractions > 0
}

func (t *agentSendWaitTarget) reconcile(sess *proto.Session, now time.Time) bool {
	if sess != nil && sess.Status == proto.StatusWorking {
		t.sawWorking = true
		return false
	}
	if sess != nil && agentSendNeedsYou(sess) {
		t.settle("needs_you", now)
		return true
	}
	if sess == nil || sess.Status == proto.StatusOffline {
		if now.Sub(t.sentAt) < agentSendOfflineGrace {
			return false
		}
		t.settle("offline", now)
		return true
	}
	if !t.sawWorking && sess.Rev <= t.baselineRev && !sess.UpdatedAt.After(t.baselineUpdatedAt) {
		return false // an unchanged idle row can still be the one from before the send
	}
	switch sess.Status {
	case proto.StatusDone, proto.StatusIdle:
		t.settle(agentSendTurnOutcome(*sess), now)
	case proto.StatusInterrupted:
		t.settle("interrupted", now)
	}
	return t.settled
}

func (s *Service) reconcileAgentSendReplyWaits(machine string, list []proto.Session, now time.Time) {
	w := &s.tasks.agentSendWaits
	var wakes []superviseSignal
	var listed map[string]*proto.Session
	w.mu.Lock()
	w.prune(now)
	for key, batch := range w.batches {
		settled := false
		for ref, target := range batch.targets {
			if ref.MachineID != machine || target.settled || now.Before(target.sentAt) {
				continue
			}
			if listed == nil {
				listed = make(map[string]*proto.Session, len(list))
				for i := range list {
					if !list[i].IsDeleted() {
						listed[list[i].SessionID] = &list[i]
					}
				}
			}
			if target.reconcile(listed[ref.SessionID], now) {
				settled = true
			}
		}
		if settled {
			if g, ok := batch.completedSignal(key); ok {
				wakes = append(wakes, g)
			}
		}
	}
	w.mu.Unlock()
	for _, g := range wakes {
		s.signal(g)
	}
}

// sweepAgentSendReplyWaits reuses cached rows: the node sends no new event for an unchanged inventory, even after
// an offline target has passed its grace period or a fast turn has ended before its send registered.
func (s *Service) sweepAgentSendReplyWaits(now time.Time) {
	if s.devs == nil {
		return
	}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	machines := map[string]bool{}
	for _, batch := range w.batches {
		for ref, target := range batch.targets {
			if !target.settled {
				machines[ref.MachineID] = true
			}
		}
	}
	w.mu.Unlock()
	for machine := range machines {
		if !s.devs.ConnectedAt(machine).IsZero() {
			if list, ok := s.devs.Sessions(machine); ok {
				s.reconcileAgentSendReplyWaits(machine, list, now)
			}
		}
	}
}

func (w *agentSendWaitTracker) prune(now time.Time) {
	for key, batch := range w.batches {
		if now.Sub(batch.lastSentAt) >= agentSendWaitTTL {
			delete(w.batches, key)
		}
	}
	for key, at := range w.handledAt {
		if now.Sub(at) >= agentSendWaitTTL {
			delete(w.handledAt, key)
		}
	}
	for key, at := range w.todoHandledAt {
		if now.Sub(at) >= agentSendWaitTTL {
			delete(w.todoHandledAt, key)
		}
	}
	for key, at := range w.retracted {
		if now.Sub(at) >= agentSendWaitTTL {
			delete(w.retracted, key)
		}
	}
	for id, at := range w.pendingRetractTodos {
		if now.Sub(at) >= agentSendWaitTTL {
			delete(w.pendingRetractTodos, id)
		}
	}
}

func (s *Service) pruneExpiredAgentSendWaits(now time.Time) {
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	w.prune(now)
	w.mu.Unlock()
}

func agentSendTimeAfterBaseline(target *agentSendWaitTarget, at time.Time) bool {
	if at.IsZero() {
		return false
	}
	if !target.baselineUpdatedAt.IsZero() {
		return at.After(target.baselineUpdatedAt)
	}
	return !at.Before(target.sentAt)
}

func agentReadHasInputBefore(items []proto.Item, endIdx int, inputID string) bool {
	if inputID == "" {
		return false
	}
	seen := false
	for i := 0; i < endIdx && i < len(items); i++ {
		it := items[i]
		if it.Role != "user" {
			continue
		}
		if it.ClientMsgID == inputID {
			seen = true
		} else if seen && it.Kind == proto.KindText {
			return false
		}
	}
	return seen
}

func agentReadInputStillUnanswered(items []proto.Item, inputID string) bool {
	if inputID == "" {
		return false
	}
	idx := -1
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Role == "user" && items[i].ClientMsgID == inputID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	for _, it := range items[idx+1:] {
		switch {
		case it.Kind == "turn_duration",
			it.Kind == proto.KindNotice && it.Text == userStoppedNotice,
			it.Role == "assistant" && it.Kind == proto.KindText && !it.Narration && strings.TrimSpace(it.Text) != "",
			it.Role == "user" && it.Kind == proto.KindText && it.ClientMsgID != inputID:
			return false
		}
	}
	return true
}

func agentReadTranscriptCompleted(target *agentSendWaitTarget, sess proto.Session, items []proto.Item) bool {
	if len(items) == 0 {
		return false
	}
	if end, closed := turnEndOf(items); closed {
		if target.inputID != "" && agentReadHasInputBefore(items, len(items), target.inputID) {
			return true
		}
		return agentSendTimeAfterBaseline(target, end.At)
	}
	if sess.Status == proto.StatusWorking {
		return false
	}
	if sess.Status != proto.StatusDone && sess.Status != proto.StatusIdle {
		return false
	}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		switch {
		case it.Kind == proto.KindNotice && it.Text != userStoppedNotice && !it.Wake && it.Task == nil && it.Injected == nil:
			continue
		case it.Kind == proto.KindText && it.Role == "assistant" && !it.Narration && strings.TrimSpace(it.Text) != "":
			if target.inputID != "" && agentReadHasInputBefore(items, i, target.inputID) {
				return true
			}
			return agentSendTimeAfterBaseline(target, it.TS)
		default:
			return false
		}
	}
	return false
}

// agentReadObservedReply reports whether reading (sess, items) at readAt observed a settled or
// completed outcome for target rather than peeking mid-turn before the reply exists.
func agentReadObservedReply(target *agentSendWaitTarget, sess proto.Session, items []proto.Item, readAt time.Time) bool {
	if target.settled {
		return true
	}
	if readAt.Before(target.sentAt) {
		return false
	}
	if target.inputID != "" && agentReadInputStillUnanswered(items, target.inputID) &&
		!agentSendNeedsYou(&sess) && sess.Status != proto.StatusInterrupted {
		return false
	}
	if agentReadTranscriptCompleted(target, sess, items) {
		return true
	}
	if sess.Status == proto.StatusWorking {
		target.sawWorking = true
		return false
	}
	if agentSendNeedsYou(&sess) {
		return true
	}
	if sess.Status == proto.StatusOffline {
		return readAt.Sub(target.sentAt) >= agentSendOfflineGrace
	}
	if !target.sawWorking && sess.Rev <= target.baselineRev && !sess.UpdatedAt.After(target.baselineUpdatedAt) {
		return false
	}
	switch sess.Status {
	case proto.StatusDone, proto.StatusIdle, proto.StatusInterrupted:
		return true
	}
	return false
}

// removeBatchTargetLocked removes ref from batch, recording any retraction and emitting a narrowed
// wake if remaining targets in the batch are already settled. w.mu is held.
func (w *agentSendWaitTracker) removeBatchTargetLocked(key agentSendWaitKey, batch *agentSendWaitBatch, ref SessionRef, at time.Time, retracts *[]superviseSignal, wakes *[]superviseSignal) {
	delete(batch.targets, ref)
	oldWakeKey := batch.wakeKey
	if oldWakeKey != "" {
		old := superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: key.Supervisor, Key: oldWakeKey}
		w.markRetractedLocked(old, at)
		*retracts = append(*retracts, old)
	}
	if len(batch.targets) == 0 {
		delete(w.batches, key)
		if oldWakeKey == "" {
			*retracts = append(*retracts, superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: key.Supervisor})
		}
		return
	}
	batch.epoch, batch.wakeKey = w.nextEpochLocked(), ""
	if g, ok := batch.completedSignal(key); ok {
		*wakes = append(*wakes, g)
	}
}

// noteAgentSendReplyRead consumes settled or already-completed waits for ref when the sending
// conversation reads it back with agent_read, while leaving mid-turn peeks waiting.
func (s *Service) noteAgentSendReplyRead(self, machine string, sess proto.Session, items []proto.Item, readAt time.Time) {
	if self == "" || machine == "" || sess.SessionID == "" {
		return
	}
	ref := SessionRef{MachineID: machine, SessionID: sess.SessionID}
	w := &s.tasks.agentSendWaits
	var retracts, wakes []superviseSignal
	observed := false
	unsettledInBatch := false
	w.mu.Lock()
	w.prune(readAt)
	for key, batch := range w.batches {
		if key.Supervisor != self {
			continue
		}
		target := batch.targets[ref]
		if target == nil {
			continue
		}
		if !agentReadObservedReply(target, sess, items, readAt) {
			unsettledInBatch = true
			continue
		}
		observed = true
		w.removeBatchTargetLocked(key, batch, ref, readAt, &retracts, &wakes)
	}
	if observed || !unsettledInBatch {
		w.recordHandledLocked(self, ref, readAt)
	}
	w.mu.Unlock()
	for _, g := range retracts {
		s.retractSuperviseSignal(g)
	}
	for _, g := range wakes {
		s.signal(g)
	}
	s.consumePendingAgentSendReplyTarget(self, ref, readAt, false)
}

// dismissAgentSendReplyTarget retires any tracked wait or pending wake for (self, ref) after an
// explicit handling action (non-tracked agent_send, agent_interrupt, agent_archive).
func (s *Service) dismissAgentSendReplyTarget(self string, ref SessionRef, at time.Time) {
	if self == "" || ref.MachineID == "" || ref.SessionID == "" {
		return
	}
	w := &s.tasks.agentSendWaits
	var retracts, wakes []superviseSignal
	w.mu.Lock()
	w.prune(at)
	w.recordHandledLocked(self, ref, at)
	for key, batch := range w.batches {
		if key.Supervisor != self || batch.targets[ref] == nil {
			continue
		}
		w.removeBatchTargetLocked(key, batch, ref, at, &retracts, &wakes)
	}
	w.mu.Unlock()
	for _, g := range retracts {
		s.retractSuperviseSignal(g)
	}
	for _, g := range wakes {
		s.signal(g)
	}
	s.consumePendingAgentSendReplyTarget(self, ref, at, false)
}

// dismissAgentSendReplyWaitsForTodo retires reply waits and pending sigAgentSendReplies wakes for
// todoID. When self is empty (closed/deleted to-do), every supervisor's waits on todoID are retired.
func (s *Service) dismissAgentSendReplyWaitsForTodo(self, todoID string, at time.Time, agents ...TodoAgent) {
	if todoID == "" {
		return
	}
	w := &s.tasks.agentSendWaits
	var retracts, wakes []superviseSignal
	w.mu.Lock()
	w.prune(at)
	w.recordTodoHandledLocked(self, todoID, at)
	for key, batch := range w.batches {
		if key.TodoID == todoID && (self == "" || key.Supervisor == self) {
			if batch.wakeKey != "" {
				old := superviseSignal{Todo: todoID, Kind: sigAgentSendReplies, To: key.Supervisor, Key: batch.wakeKey}
				w.markRetractedLocked(old, at)
				retracts = append(retracts, old)
			} else {
				retracts = append(retracts, superviseSignal{Todo: todoID, Kind: sigAgentSendReplies, To: key.Supervisor})
			}
			delete(w.batches, key)
			continue
		}
		if self != "" && key.Supervisor == self && key.TodoID == "" && len(agents) > 0 {
			for _, a := range agents {
				if a.ReleasedAt != nil || a.DismissedAt != nil {
					continue
				}
				ref := SessionRef{MachineID: a.MachineID, SessionID: a.SessionID}
				if target := batch.targets[ref]; target != nil && target.settled {
					w.recordHandledLocked(self, ref, at)
					w.removeBatchTargetLocked(key, batch, ref, at, &retracts, &wakes)
					if w.batches[key] == nil {
						break
					}
				}
			}
		}
	}
	w.mu.Unlock()
	for _, g := range retracts {
		s.retractSuperviseSignal(g)
	}
	for _, g := range wakes {
		s.signal(g)
	}
	s.retractPendingAgentSendRepliesForTodo(self, todoID, at)
}

// markAgentSendReplyTodoDone records a to-do close under only the leaf agentSendWaits mutex so
// setTodoRow callers that still hold relays.mu (e.g. commitExpiredQuestionAnswer) cannot deadlock.
// todoRowSet flushes the durable SupervisePending retraction after releasing outer locks.
func (s *Service) markAgentSendReplyTodoDone(todoID string, at time.Time) {
	if todoID == "" {
		return
	}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	w.prune(at)
	w.recordTodoHandledLocked("", todoID, at)
	for key, batch := range w.batches {
		if key.TodoID != todoID {
			continue
		}
		if batch.wakeKey != "" {
			w.markRetractedLocked(superviseSignal{Todo: todoID, Kind: sigAgentSendReplies, To: key.Supervisor, Key: batch.wakeKey}, at)
		}
		delete(w.batches, key)
	}
	if w.pendingRetractTodos == nil {
		w.pendingRetractTodos = make(map[string]time.Time)
	}
	if prev, ok := w.pendingRetractTodos[todoID]; !ok || at.After(prev) {
		w.pendingRetractTodos[todoID] = at
	}
	w.mu.Unlock()
}

func (s *Service) flushPendingAgentSendReplyTodoRetractions() {
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	if len(w.pendingRetractTodos) == 0 {
		w.mu.Unlock()
		return
	}
	pending := w.pendingRetractTodos
	w.pendingRetractTodos = nil
	w.mu.Unlock()
	for todoID, at := range pending {
		s.retractPendingAgentSendRepliesForTodo("", todoID, at)
	}
}

// noteAgentSendInteractionAnswered retracts a pending needs_you wake for (self, machine, sessionID)
// and resets an active tracked target to wait for the post-answer reply.
func (s *Service) noteAgentSendInteractionAnswered(self, machine, sessionID string, sess proto.Session, at time.Time) {
	if self == "" || machine == "" || sessionID == "" {
		return
	}
	ref := SessionRef{MachineID: machine, SessionID: sessionID}
	w := &s.tasks.agentSendWaits
	var retracts []superviseSignal
	activeInBatch := false
	w.mu.Lock()
	w.prune(at)
	for key, batch := range w.batches {
		if key.Supervisor != self {
			continue
		}
		target := batch.targets[ref]
		if target == nil {
			continue
		}
		if target.settled && target.outcome == "needs_you" {
			activeInBatch = true
			if batch.wakeKey != "" {
				old := superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: self, Key: batch.wakeKey}
				w.markRetractedLocked(old, at)
				retracts = append(retracts, old)
			} else {
				retracts = append(retracts, superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: self})
			}
			target.settled, target.outcome, target.settledAt = false, "", time.Time{}
			target.sawWorking = false
			target.sentAt, target.inputID = at, ""
			target.baselineRev, target.baselineUpdatedAt = sess.Rev, sess.UpdatedAt
			batch.epoch, batch.wakeKey = w.nextEpochLocked(), ""
			if at.After(batch.lastSentAt) {
				batch.lastSentAt = at
			}
		} else if !target.settled {
			activeInBatch = true
		}
	}
	if !activeInBatch {
		w.recordHandledLocked(self, ref, at)
	}
	w.mu.Unlock()
	for _, g := range retracts {
		s.retractSuperviseSignal(g)
	}
	if !activeInBatch {
		s.consumePendingAgentSendReplyTarget(self, ref, at, true)
	}
}

func parseAgentSendDetailRefs(detail string) []SessionRef {
	if strings.TrimSpace(detail) == "" {
		return nil
	}
	var refs []SessionRef
	for _, part := range strings.Split(detail, "; ") {
		idx := strings.LastIndex(part, " (")
		if idx < 0 {
			continue
		}
		rest := part[idx+2:]
		end := strings.Index(rest, "):")
		if end <= 0 {
			continue
		}
		mid, sid, ok := strings.Cut(rest[:end], "/")
		if ok && mid != "" && sid != "" {
			refs = append(refs, SessionRef{MachineID: mid, SessionID: sid})
		}
	}
	return refs
}

func narrowAgentSendSignal(g superviseSignal, ref SessionRef, at time.Time, onlyNeedsYou bool, nextEpoch func() uint64) (superviseSignal, bool, bool) {
	if len(g.AgentSendTargets) > 0 {
		remaining := make([]agentSendWakeTarget, 0, len(g.AgentSendTargets))
		removed := false
		for _, t := range g.AgentSendTargets {
			if t.MachineID == ref.MachineID && t.SessionID == ref.SessionID &&
				(!onlyNeedsYou || t.Outcome == "needs_you") &&
				(t.SettledAt.IsZero() || !t.SettledAt.After(at)) {
				removed = true
				continue
			}
			remaining = append(remaining, t)
		}
		if !removed {
			return superviseSignal{}, false, false
		}
		if len(remaining) == 0 {
			return superviseSignal{}, true, true
		}
		detail, incomplete, latestAt, sorted := formatAgentSendTargets(remaining)
		narrowed := g
		narrowed.Key = fmt.Sprintf("%s~%d", g.Key, nextEpoch())
		narrowed.Detail = detail
		narrowed.AgentSendIncomplete = incomplete
		narrowed.AgentSendTargets = sorted
		narrowed.PendingPredecessors = nil
		if !latestAt.IsZero() {
			narrowed.At = latestAt
		}
		return narrowed, true, false
	}
	if !g.At.IsZero() && g.At.After(at) {
		return superviseSignal{}, false, false
	}
	needle := fmt.Sprintf("(%s/%s):", ref.MachineID, ref.SessionID)
	parts := strings.Split(g.Detail, "; ")
	remaining := make([]string, 0, len(parts))
	removed := false
	for _, part := range parts {
		if strings.Contains(part, needle) && (!onlyNeedsYou || strings.HasSuffix(strings.TrimSpace(part), ": needs_you")) {
			removed = true
			continue
		}
		if strings.TrimSpace(part) != "" {
			remaining = append(remaining, part)
		}
	}
	if !removed {
		return superviseSignal{}, false, false
	}
	if len(remaining) == 0 {
		return superviseSignal{}, true, true
	}
	narrowed := g
	narrowed.Key = fmt.Sprintf("%s~%d", g.Key, nextEpoch())
	narrowed.Detail = strings.Join(remaining, "; ")
	narrowed.AgentSendIncomplete = false
	for _, part := range remaining {
		if !strings.HasSuffix(strings.TrimSpace(part), ": replied") {
			narrowed.AgentSendIncomplete = true
			break
		}
	}
	narrowed.PendingPredecessors = nil
	return narrowed, true, false
}

func clearEmptyBatchBucketLocked(b *superviseBook, to string) {
	if to == "" {
		return
	}
	for _, other := range b.pending {
		if other.batchTo == to {
			return
		}
	}
	delete(b.batch, to)
}

// consumePendingAgentSendReplyTarget narrows or retracts restored pending/durable sigAgentSendReplies
// entries for self when ref is read or handled after a restart (when w.batches has no live batch).
func (s *Service) consumePendingAgentSendReplyTarget(self string, ref SessionRef, at time.Time, onlyNeedsYou bool) {
	b := &s.supervise
	w := &s.tasks.agentSendWaits
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()

	liveOwned := func(g superviseSignal) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		batch := w.batches[agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}]
		return batch != nil && batch.wakeKey != "" && batch.wakeKey == g.Key
	}
	markAndNext := func(old superviseSignal) func() uint64 {
		return func() uint64 {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.markRetractedLocked(old, at)
			return w.nextEpochLocked()
		}
	}
	markRetracted := func(old superviseSignal) {
		w.mu.Lock()
		w.markRetractedLocked(old, at)
		w.mu.Unlock()
	}

	type narrowedEntry struct {
		oldKey string
		rep    superviseSignal
	}
	narrowedByID := map[string]narrowedEntry{}
	deletedByID := map[string]superviseSignal{}
	for id, cur := range b.pending {
		if cur.Kind != sigAgentSendReplies || cur.To != self || liveOwned(cur) {
			continue
		}
		narrowed, changed, drop := narrowAgentSendSignal(cur, ref, at, onlyNeedsYou, markAndNext(cur))
		if !changed {
			continue
		}
		markRetracted(cur)
		b.forgetToldLocked(cur)
		if drop {
			delete(b.pending, id)
			clearEmptyBatchBucketLocked(b, cur.batchTo)
			deletedByID[id] = cur
		} else {
			b.pending[id] = narrowed
			narrowedByID[id] = narrowedEntry{oldKey: cur.Key, rep: narrowed}
		}
	}

	r := &s.relays
	r.mu.Lock()
	if s.relayLocked(context.Background()) && len(r.st.SupervisePending) > 0 {
		previous := maps.Clone(r.st.SupervisePending)
		next := maps.Clone(previous)
		dirty := false
		for id, cur := range next {
			if cur.Kind != sigAgentSendReplies || cur.To != self || liveOwned(cur) {
				continue
			}
			if entry, ok := narrowedByID[id]; ok && cur.Key == entry.oldKey {
				next[id] = entry.rep
				dirty = true
				continue
			}
			if del, ok := deletedByID[id]; ok && cur.Key == del.Key {
				delete(next, id)
				dirty = true
				continue
			}
			narrowed, changed, drop := narrowAgentSendSignal(cur, ref, at, onlyNeedsYou, markAndNext(cur))
			if !changed {
				continue
			}
			markRetracted(cur)
			b.forgetToldLocked(cur)
			if drop {
				delete(next, id)
			} else {
				next[id] = narrowed
			}
			dirty = true
		}
		if dirty {
			if len(next) == 0 {
				next = nil
			}
			r.st.SupervisePending = next
			if err := s.saveRelayLocked(); err != nil {
				r.st.SupervisePending = previous
				s.logf("supervise: could not update pending agent_send_replies after read: %v", err)
			}
		}
	}
	r.mu.Unlock()
}

func (s *Service) retractPendingAgentSendRepliesForTodo(self, todoID string, at time.Time) {
	prefix := todoID + "|" + sigAgentSendReplies + "@"
	matches := func(id string, g superviseSignal) bool {
		if g.Kind != sigAgentSendReplies || g.Todo != todoID || !strings.HasPrefix(id, prefix) {
			return false
		}
		return self == "" || g.To == self
	}
	b := &s.supervise
	w := &s.tasks.agentSendWaits
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	var retracted []superviseSignal
	for id, cur := range b.pending {
		if !matches(id, cur) {
			continue
		}
		delete(b.pending, id)
		clearEmptyBatchBucketLocked(b, cur.batchTo)
		b.forgetToldLocked(cur)
		retracted = append(retracted, cur)
	}
	r := &s.relays
	r.mu.Lock()
	if s.relayLocked(context.Background()) && len(r.st.SupervisePending) > 0 {
		previous := maps.Clone(r.st.SupervisePending)
		next := maps.Clone(previous)
		dirty := false
		for id, cur := range next {
			if !matches(id, cur) {
				continue
			}
			delete(next, id)
			b.forgetToldLocked(cur)
			retracted = append(retracted, cur)
			dirty = true
		}
		if dirty {
			if len(next) == 0 {
				next = nil
			}
			r.st.SupervisePending = next
			if err := s.saveRelayLocked(); err != nil {
				r.st.SupervisePending = previous
				s.logf("supervise: could not retract pending agent_send_replies for %s: %v", todoID, err)
			}
		}
	}
	r.mu.Unlock()
	if len(retracted) > 0 {
		w.mu.Lock()
		for _, g := range retracted {
			w.markRetractedLocked(g, at)
		}
		w.mu.Unlock()
	}
}

// The generation check covers an observation or digest retry racing with a later send's retraction,
// as well as restored wakes whose targets were already read or whose to-do was already handled.
func (s *Service) agentSendReplyWakeCurrent(g superviseSignal) bool {
	if g.Kind != sigAgentSendReplies {
		return true
	}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isRetractedLocked(g) {
		return false
	}
	if batch := w.batches[agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}]; batch != nil {
		return batch.wakeKey != "" && batch.wakeKey == g.Key
	}
	if g.agentSendTracked {
		return false
	}
	if w.isTodoHandledLocked(g) {
		return false
	}
	if len(g.AgentSendTargets) > 0 {
		return len(w.unreadTargetsLocked(g.To, g.At, g.AgentSendTargets)) > 0
	}
	if refs := parseAgentSendDetailRefs(g.Detail); len(refs) > 0 && w.allRefsHandledLocked(g.To, g.At, refs) {
		return false
	}
	return true
}

// agentSendReplyStillValid revalidates a sigAgentSendReplies signal before rendering or retrying a
// tried queued relay. Untried restored wakes can narrow to only remaining unread targets; tried
// queued relays keep their exact text while unread targets remain and drop once all are handled.
func (s *Service) agentSendReplyStillValid(g superviseSignal, triedQueued bool) (superviseSignal, bool) {
	if g.Kind != sigAgentSendReplies {
		return g, true
	}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	defer w.mu.Unlock()
	if !triedQueued {
		if w.isRetractedLocked(g) {
			return superviseSignal{}, false
		}
		if batch := w.batches[agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}]; batch != nil {
			if batch.wakeKey != "" && batch.wakeKey == g.Key {
				return g, true
			}
			return superviseSignal{}, false
		}
		if g.agentSendTracked {
			return superviseSignal{}, false
		}
	}
	if w.isTodoHandledLocked(g) {
		return superviseSignal{}, false
	}
	if len(g.AgentSendTargets) > 0 {
		unread := w.unreadTargetsLocked(g.To, g.At, g.AgentSendTargets)
		if len(unread) == 0 {
			return superviseSignal{}, false
		}
		if !triedQueued && len(unread) < len(g.AgentSendTargets) {
			detail, incomplete, latestAt, sorted := formatAgentSendTargets(unread)
			g.Detail = detail
			g.AgentSendIncomplete = incomplete
			g.AgentSendTargets = sorted
			if !latestAt.IsZero() {
				g.At = latestAt
			}
		}
		return g, true
	}
	if refs := parseAgentSendDetailRefs(g.Detail); len(refs) > 0 && w.allRefsHandledLocked(g.To, g.At, refs) {
		return superviseSignal{}, false
	}
	return g, true
}

func (s *Service) retireAgentSendReplyWakes(list []superviseSignal) {
	w := &s.tasks.agentSendWaits
	now := time.Now()
	for _, g := range list {
		if g.Kind != sigAgentSendReplies {
			continue
		}
		key := agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}
		w.mu.Lock()
		w.markRetractedLocked(g, now)
		if batch := w.batches[key]; batch != nil && batch.wakeKey == g.Key {
			delete(w.batches, key)
		}
		w.mu.Unlock()
	}
}

// retireDeliveredAgentSendReplyWakes retires delivered targets even when a concurrent follow-up
// agent_send expanded the batch while tryDirectRelay was in flight.
func (s *Service) retireDeliveredAgentSendReplyWakes(list []superviseSignal) {
	w := &s.tasks.agentSendWaits
	now := time.Now()
	var retracts, wakes []superviseSignal
	w.mu.Lock()
	for _, g := range list {
		if g.Kind != sigAgentSendReplies {
			continue
		}
		w.markRetractedLocked(g, now)
		key := agentSendWaitKey{Supervisor: g.To, TodoID: g.Todo}
		batch := w.batches[key]
		if batch == nil {
			continue
		}
		if batch.wakeKey == g.Key {
			delete(w.batches, key)
			continue
		}
		removed := false
		for _, dt := range g.AgentSendTargets {
			ref := SessionRef{MachineID: dt.MachineID, SessionID: dt.SessionID}
			if cur := batch.targets[ref]; cur != nil && cur.settled && (dt.SentAt.IsZero() || !cur.sentAt.After(dt.SentAt)) {
				delete(batch.targets, ref)
				removed = true
			}
		}
		if !removed {
			continue
		}
		oldWakeKey := batch.wakeKey
		if oldWakeKey != "" {
			old := superviseSignal{Todo: key.TodoID, Kind: sigAgentSendReplies, To: key.Supervisor, Key: oldWakeKey}
			w.markRetractedLocked(old, now)
			retracts = append(retracts, old)
		}
		if len(batch.targets) == 0 {
			delete(w.batches, key)
			continue
		}
		batch.epoch, batch.wakeKey = w.nextEpochLocked(), ""
		if next, ok := batch.completedSignal(key); ok {
			wakes = append(wakes, next)
		}
	}
	w.mu.Unlock()
	for _, g := range retracts {
		s.retractSuperviseSignal(g)
	}
	for _, g := range wakes {
		s.signal(g)
	}
}

func (s *Service) retargetAgentSendWaits(oldSupervisor, newSupervisor string, todoIDs map[string]bool) {
	if oldSupervisor == "" || newSupervisor == "" || oldSupervisor == newSupervisor || len(todoIDs) == 0 {
		return
	}
	w := &s.tasks.agentSendWaits
	w.mu.Lock()
	defer w.mu.Unlock()
	for todoID := range todoIDs {
		oldKey, newKey := agentSendWaitKey{oldSupervisor, todoID}, agentSendWaitKey{newSupervisor, todoID}
		if batch, ok := w.batches[oldKey]; ok {
			delete(w.batches, oldKey)
			if existing := w.batches[newKey]; existing != nil {
				if existing.targets == nil {
					existing.targets = map[SessionRef]*agentSendWaitTarget{}
				}
				for ref, target := range batch.targets {
					if _, has := existing.targets[ref]; !has {
						existing.targets[ref] = target
					}
				}
			} else {
				w.batches[newKey] = batch
			}
		}
		if at, ok := w.todoHandledAt[oldKey]; ok {
			delete(w.todoHandledAt, oldKey)
			if at.After(w.todoHandledAt[newKey]) {
				if w.todoHandledAt == nil {
					w.todoHandledAt = map[agentSendWaitKey]time.Time{}
				}
				w.todoHandledAt[newKey] = at
			}
		}
	}
}
