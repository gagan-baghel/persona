package assistant

import (
	"context"
	"errors"
	"slices"
	"time"

	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/proto"
)

type prEventDelivery struct {
	Event     prRoutedEvent
	ParkAt    time.Time        `json:",omitzero"`
	Round     string           `json:",omitempty"`
	Failure   string           `json:",omitempty"`
	NodeQueue bool             `json:",omitempty"`
	Signal    *superviseSignal `json:",omitempty"`
}

func prEventDeliveryKey(ev prRoutedEvent) todoruntime.Key {
	return todoruntime.NewKey(ev.TodoID, prEventDedupeKey(ev), todoruntime.PREvent())
}

type prRouteAnswer struct {
	fallback todoruntime.Key
	cause    error
}

// routePREvent transfers a replayable forge observation to the Outbox before resolving a destination.
// Feedback cursors can advance as soon as the Outbox owns the event.
func (s *Service) routePREvent(ctx context.Context, t Todo, ev prRoutedEvent, held *TaskReview) (prRouteAnswer, error) {
	box, ok := s.todoOutbox()
	if !ok {
		if !ev.ParkAt.IsZero() {
			return prRouteAnswer{cause: errors.New("PR event delivery store unavailable")}, nil
		}
		return prRouteAnswer{}, errors.New("PR event delivery store unavailable")
	}
	key := prEventDeliveryKey(ev)
	s.prEventLocks.acquire(key.Round())
	defer s.prEventLocks.release(key.Round())
	e, found, err := box.Lookup(ctx, key)
	if err != nil {
		return prRouteAnswer{}, err
	}
	if !found {
		d := prEventDelivery{Event: ev}
		if held != nil && externalParkPRURL(held) == triageNormalizePRURL(ev.PRURL) {
			d.ParkAt = held.At
		}
		if needsUserWakeEligible(t) {
			d.Round = s.needsUserRoundKey(t)
			d.Failure = "the task is waiting for the owner"
		}
		// A pre-upgrade receipt either owned the send or left its fallback in the durable supervision queue.
		// Its historical outcome remains readable without writing a second route ledger.
		var legacy map[string]prEventRouteRecord
		if _, err := s.store().Setting(ctx, prEventRouteDedupKey, &legacy); err != nil {
			return prRouteAnswer{}, err
		}
		if prior, ok := legacy[key.Round()]; ok {
			if !prior.FallbackPending {
				return prRouteAnswer{}, nil
			}
			d.Round, d.Failure = prior.NeedsUserRound, "previous Agent delivery is unconfirmed"
		}
		e, _, err = box.Enqueue(ctx, key, d)
		if err != nil {
			return prRouteAnswer{}, err
		}
	}
	return s.dispatchPREvent(ctx, box, e)
}

func (s *Service) dispatchPREvent(ctx context.Context, box todoruntime.Outbox, e todoruntime.Envelope) (prRouteAnswer, error) {
	if e.State() == todoruntime.Acked() {
		return prRouteAnswer{}, nil
	}
	var d prEventDelivery
	if err := e.Decode(&d); err != nil {
		return prRouteAnswer{}, err
	}
	if d.Signal != nil {
		return prRouteAnswer{}, nil
	}
	if d.Failure != "" { // a failed delivery falls back to the supervisor only for a PR the task still delivers
		valid, err := s.stageDelivery(ctx, d.Event.TodoID, d.Event.PRURL)
		if valid && d.Event.isFeedback() {
			_, valid, err = s.prEventTarget(ctx, d)
		}
		if err != nil {
			return prRouteAnswer{}, err
		} else if !valid {
			return prRouteAnswer{}, box.Discard(ctx, e)
		}
		return prRouteAnswer{fallback: e.Key(), cause: errors.New(d.Failure)}, nil
	}
	t, valid, err := s.prEventTarget(ctx, d)
	if err != nil {
		return prRouteAnswer{}, err
	}
	if e.Transport().Kind() == todoruntime.Worker() {
		landed, err := s.todoSessionReceipt(ctx, e.Transport())
		if landed {
			return prRouteAnswer{}, box.Ack(ctx, e)
		}
		if err != nil && valid && s.todoHasDeliveryAgent(t, e.Transport().Machine(), e.Transport().Session()) {
			return prRouteAnswer{}, err
		}
		if valid && d.NodeQueue {
			if c, ok := s.session(ctx, e.Transport().Machine(), e.Transport().Session()); ok && c.Status == proto.StatusWorking {
				return prRouteAnswer{}, nil // a node-owned input may still be behind its current turn
			}
		}
	}
	if !valid {
		return prRouteAnswer{}, box.Discard(ctx, e)
	}
	var dispatchErr error
	replay := e.Transport().Kind() == todoruntime.Worker()
	before := func(machine, session, id string) error {
		if e.Transport().Kind() == todoruntime.Worker() && (e.Transport().Machine() != machine || e.Transport().Session() != session) {
			return errors.New("the previous Agent delivery is unconfirmed and its target changed")
		}
		latest, current, err := s.prEventTarget(ctx, d)
		if err != nil || !current {
			dispatchErr = errors.Join(err, errors.New("PR event changed before dispatch"))
			return dispatchErr
		}
		if !s.todoHasDeliveryAgent(latest, machine, session) {
			return errors.New("the Agent is no longer bound to the task")
		}
		var won bool
		var next todoruntime.Envelope
		next, won, dispatchErr = box.Dispatch(ctx, e, todoruntime.NewTransport(todoruntime.Worker(), id, machine, session))
		if dispatchErr == nil && !won {
			dispatchErr = errors.New("PR event dispatch was superseded")
		}
		if dispatchErr == nil {
			e = next
		}
		return dispatchErr
	}
	receipt, err := s.deliverPREventToAgent(ctx, t, d.Event, e.Key().Round(), before)
	if dispatchErr != nil {
		return prRouteAnswer{}, dispatchErr
	}
	// The outcome of a node write is independent of the polling request's deadline.
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), relayWriteTimeout)
	defer cancel()
	if err == nil {
		if receipt.queued() {
			d.NodeQueue = true
			return prRouteAnswer{}, box.ReplacePayload(settle, e, d)
		}
		if replay {
			// A retry can receive the node's deduplication response for an earlier queued input.
			if landed, err := s.todoSessionReceipt(settle, e.Transport()); !landed {
				return prRouteAnswer{}, err
			}
		}
		return prRouteAnswer{}, box.Ack(settle, e)
	}
	if sendUnknown(err) && e.Transport().Kind() == todoruntime.Worker() {
		if landed, _ := s.todoSessionReceipt(settle, e.Transport()); landed {
			return prRouteAnswer{}, box.Ack(settle, e)
		}
	}
	d.Failure = clip(oneLine(err.Error()), 200)
	if err := box.ReplacePayload(settle, e, d); err != nil {
		return prRouteAnswer{}, err
	}
	return prRouteAnswer{fallback: e.Key(), cause: errors.New(d.Failure)}, nil
}

func (s *Service) todoHasDeliveryAgent(t Todo, machine, session string) bool {
	return slices.ContainsFunc(t.Agents, func(a TodoAgent) bool {
		return a.SessionID == session && a.ReleasedAt == nil && a.DismissedAt == nil && s.canonical(a.MachineID) == s.canonical(machine)
	})
}

func (s *Service) prEventTarget(ctx context.Context, d prEventDelivery) (Todo, bool, error) {
	ev := d.Event
	t, ok := s.todoNow(ev.TodoID)
	if !ok || !taskOpen(t) || ev.ParkAt.IsZero() && !s.prEventsRouteToAgentOn(ctx) {
		return t, false, nil
	}
	if !ev.ParkAt.IsZero() {
		p := todoParking(t)
		if p == nil || !p.At.Equal(ev.ParkAt) || needsUserWakeEligible(t) {
			return t, false, nil
		}
	}
	if d.Round != "" && (!needsUserWakeEligible(t) || s.needsUserRoundKey(t) != d.Round) {
		return t, false, nil
	}
	// Only a PR the task delivers takes an event to its Agent: a PR it only waits on wakes the park instead.
	if delivers, err := s.stageDelivery(ctx, t.ID, ev.PRURL); !delivers {
		return t, false, err
	}
	if !d.ParkAt.IsZero() {
		p := todoParking(t)
		if p != nil && p.At.Equal(d.ParkAt) && externalParkPRURL(p) == triageNormalizePRURL(ev.PRURL) {
			f := p.ExternalPR
			return t, f == nil || ev.CheckedAt.After(f.CheckedAt) || f.State == "open" && f.HeadOID == ev.HeadSHA, nil
		}
	}
	if !ev.ParkAt.IsZero() {
		p := prFacts(t, ev.PRURL)
		if p == nil || p.HeadOID != ev.HeadSHA {
			return t, false, nil
		}
		switch ev.Kind {
		case prEventKindMerged:
			return t, p.State == "merged", nil
		case prEventKindClosed:
			return t, p.State == "closed", nil
		case prEventKindReview:
			return t, p.State == "open", nil
		}
	}
	if ev.isFeedback() {
		p := s.prFeedbackBinding(t, ev.PRURL)
		return t, p != nil && (ev.followsPRDiscussion() || p.HeadOID == ev.HeadSHA), nil
	}
	p := prFacts(t, ev.PRURL)
	if p == nil || p.State != "open" || p.HeadOID != ev.HeadSHA {
		return t, false, nil
	}
	switch ev.Kind {
	case prEventKindConflict:
		return t, p.Conflicts, nil
	case prEventKindCIFailure:
		return t, p.Checks == "failure", nil
	case prEventKindReview:
		return t, p.Review == "changes_requested", nil
	}
	return t, false, nil
}

func (s *Service) deliverPRFeedback(ctx context.Context, t Todo, ev prRoutedEvent) error {
	answer, err := s.routePREvent(ctx, t, ev, nil)
	if err != nil || answer.cause == nil {
		return err
	}
	return s.queuePRFallback(ctx, t, ev, answer)
}

func (s *Service) queuePRFallback(ctx context.Context, t Todo, ev prRoutedEvent, answer prRouteAnswer) error {
	if t.Supervision == nil {
		return answer.cause
	}
	// Register the PR-channel announcement with the shared window so a concurrent Inbox parked fallback for the
	// same head collapses onto this wake instead of raising a second supervision round (#34981). The durable wake
	// below stays authoritative; the window only coordinates the redundant cross-channel announcement.
	s.prCoalesceVerdict(ev, !ev.ParkAt.IsZero())
	g := prEventFallbackSignal(t.ID, ev, answer.cause)
	if ev.Kind == prEventKindConflict {
		g = prConflictSignal(t.ID, ev.PRURL, ev.HeadSHA)
	}
	if ev.isFeedback() && needsUserWakeEligible(t) {
		var ok bool
		g, ok = s.needsUserPRFeedbackSignal(ctx, t, ev, s.needsUserRoundKey(t))
		if !ok {
			return answer.cause
		}
	}
	return s.enqueuePRStatusWake(ctx, g, []todoruntime.Key{answer.fallback})
}

// enqueuePRStatusWake stores the exact existing supervisor wake as the next route of the same PR envelope.
func (s *Service) enqueuePRStatusWake(ctx context.Context, g superviseSignal, fallback []todoruntime.Key, covers ...todoruntime.Key) error {
	fallback = slices.DeleteFunc(fallback, func(k todoruntime.Key) bool { return k.TodoID() == "" })
	if len(fallback) == 0 {
		return s.enqueueTodoWake(ctx, g, covers...)
	}
	box, ok := s.todoOutbox()
	if !ok {
		return errors.New("PR event delivery store unavailable")
	}
	g.Deliveries = fallback
	covers = append(covers, wakeDeliveryKey(g))
	if g.At.IsZero() {
		g.At = time.Now().UTC()
	}
	for _, key := range fallback {
		e, found, err := box.Lookup(ctx, key)
		if err != nil {
			return err
		}
		if !found || e.State() == todoruntime.Acked() {
			continue
		}
		var d prEventDelivery
		if err := e.Decode(&d); err != nil {
			return err
		}
		d.Signal = &g
		if err := box.ReplacePayload(ctx, e, d, covers...); err != nil {
			return err
		}
	}
	s.signal(g)
	return nil
}

type prStatusRoutes struct {
	conflict, review, terminal                         bool
	conflictFallback, reviewFallback, terminalFallback todoruntime.Key
}

func (s *Service) routePREvents(ctx context.Context, t Todo, cur todoStage, held *TaskReview, status TodoPRStatus) (prStatusRoutes, error) {
	var routes prStatusRoutes
	if held != nil && held.AgentWait != nil && held.AgentWait.Outcome == "" {
		// wait_until owns the exact worker and requested event subset. The generic PR router must not send a
		// conflict/CI/review/close to another worker or raise supervisor fallback before the requested condition.
		return routes, nil
	}
	for _, ev := range extractPREvents(t, cur, held, status) {
		answer, err := s.routePREvent(ctx, t, ev, held)
		if err != nil {
			return routes, err
		}
		switch {
		case ev.Kind == prEventKindMerged || ev.Kind == prEventKindClosed:
			routes.terminal, routes.terminalFallback = answer.cause == nil, answer.fallback
			if answer.cause != nil && (parkPREvent(held) == prEventMerged && status.State == "closed" ||
				externalParkPRURL(held) == "" && !parkPRsResolved(t, held, status.URL, nil)) {
				if err := s.queuePRFallback(ctx, t, ev, answer); err != nil {
					return routes, err
				}
			}
		case ev.Kind == prEventKindConflict:
			routes.conflict, routes.conflictFallback = answer.cause == nil, answer.fallback
		case ev.Kind == prEventKindReview && (parkReviewChangeRequested(held, status) || externalParkPRURL(held) != "" && status.submittedReview.ID > 0 && parkPREvent(held) == prEventTerminalOrReview):
			routes.review, routes.reviewFallback = answer.cause == nil, answer.fallback
		case answer.cause != nil:
			if err := s.queuePRFallback(ctx, t, ev, answer); err != nil {
				return routes, err
			}
		}
	}
	return routes, nil
}

func (s *Service) replayPREvent(ctx context.Context, box todoruntime.Outbox, observed todoruntime.Envelope) error {
	key := observed.Key()
	s.prEventLocks.acquire(key.Round())
	defer s.prEventLocks.release(key.Round())
	e, ok, err := box.Lookup(ctx, key)
	if err != nil || !ok || e.State() == todoruntime.Acked() {
		return err
	}
	var d prEventDelivery
	if err := e.Decode(&d); err != nil {
		return err
	}
	if d.Signal != nil {
		return s.replayTodoWake(ctx, box, e, *d.Signal)
	}
	answer, err := s.dispatchPREvent(ctx, box, e)
	if err != nil || answer.cause == nil {
		return err
	}
	t, ok := s.todoNow(key.TodoID())
	if !ok {
		return box.Discard(ctx, e)
	}
	return s.queuePRFallback(ctx, t, d.Event, answer)
}
