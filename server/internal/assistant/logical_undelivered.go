package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/logicalrow"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// A logical conversation's input queue, as its owner sees it (docs/operations/logical-input-reconciliation.md
// "Delivery deadline", #17348's follow-up).
//
// Every input that has not gone in is on the conversation's row as an undelivered message (proto.Session.Undelivered,
// the same bubbles #10194 draws), with why: queued, waiting behind an input whose receipt is not in, waiting for an
// engine switch, awaiting its own receipt until a deadline, or expired. A send that is queued answers with its bubble at
// once (logicalQueuedReply). Only inputs still in the queue contribute to the conversation's activity.
//
// An attempt whose receipt is still unknown at its deadline expires (expireLogicalInput): the payload stays, nothing
// is sent again by itself, and the queue behind it goes on at once. Its owner then picks Retry (sent once more, last in
// the queue) or Delete through the undelivered routes (logicalOwnerAction).

// logicalInputDeliveryDeadline is how long an attempt may wait for its receipt before it expires. A var so tests
// shorten it; PERSONA_INPUT_DELIVERY_DEADLINE overrides it within logicalrow.InputDeadlineMin..Max (main.go).
var logicalInputDeliveryDeadline = logicalrow.InputDeadlineDefault

// logicalInputDeadlineFrom parses the override; ok=false keeps the default. The bounds and parser
// live in logicalrow.ParseInputDeadline (#34788, Lane C); this is the root forwarder.
func logicalInputDeadlineFrom(v string) (time.Duration, bool) {
	return logicalrow.ParseInputDeadline(v)
}

// logicalUndeliveredLimit bounds the inputs one snapshot reads across all conversations.
const logicalUndeliveredLimit = 2000

type logicalInputDeadlineStore interface {
	ExpireConversationInput(context.Context, string, string, int64, db.ConversationInput, string, time.Time) (bool, error)
	ConversationUndeliveredInputs(context.Context, int) ([]db.ConversationUndeliveredInput, error)
	ConversationInputOwners(context.Context, string, string) ([]string, error)
	ResolveExpiredConversationInput(context.Context, string, string, string, string, bool) (bool, error)
}

// expireLogicalInput settles input, still unconfirmed for reason, once its deadline passed, and lets the queue behind
// it go on now rather than at the next sweep. Before the deadline it does nothing: the reconciler asks again.
func (s *Service) expireLogicalInput(ctx context.Context, st logicalSwitchStore, c *db.LogicalConversation, input db.ConversationInput, reason string) error {
	store, ok := st.(logicalInputDeadlineStore)
	now := time.Now()
	if s.logicalInputClock != nil {
		now = s.logicalInputClock()
	}
	if !ok || input.ClaimedAt.IsZero() || now.Sub(input.ClaimedAt) < logicalInputDeliveryDeadline {
		return nil
	}
	expired, err := store.ExpireConversationInput(ctx, c.MachineID, c.SessionID, c.Epoch, input, "delivery deadline passed: "+reason, now.Add(-logicalInputDeliveryDeadline))
	if err != nil || !expired {
		return err
	}
	s.logf("assistant: input %s of %s/%s expired unconfirmed after %s; later input goes on", short(input.ClientMsgID), c.MachineID, short(c.SessionID), logicalInputDeliveryDeadline)
	next, err := st.LogicalConversation(ctx, c.MachineID, c.SessionID)
	if err != nil {
		return err
	}
	s.logicalRebind(ctx, next)
	s.logicalChanged()
	s.publishSoon()
	s.historyWake()
	if next == nil || next.Deleted {
		return nil
	}
	s.logicalInputFailed(ctx, st, next.MachineID, next.SessionID, input.ClientMsgID)
	return s.drainLogicalInput(ctx, st, next)
}

// A failed input may never produce a turn-end event. Release only its own
// unstarted turn and recheck held relays through the ordinary idle gates.
func (s *Service) logicalInputFailed(ctx context.Context, st logicalSwitchStore, machine, id, msg string) {
	b := &s.relays
	b.mu.Lock()
	if turn, ok := b.ownerTurns[id]; ok && msg != "" && turn.clientMsgID == msg && !turn.working {
		delete(b.ownerTurns, id)
	}
	b.mu.Unlock()
	if s.queuedFor(id) > 0 {
		if pending, err := st.ConversationInputPending(ctx, machine, id); err == nil && !pending {
			s.drainIfIdle(ctx, machine, id)
		}
	}
}

// logicalUndeliveredViews is every logical conversation's undelivered input, keyed by its public (machine, session).
// ok=false: the store could not be read, and the snapshot is partial.
func (s *Service) logicalUndeliveredViews(ctx context.Context) (map[[2]string][]proto.UndeliveredMessage, bool) {
	store, capable := s.store().(logicalInputDeadlineStore)
	if !capable {
		return nil, true
	}
	rows, err := store.ConversationUndeliveredInputs(ctx, logicalUndeliveredLimit)
	if err != nil {
		s.logf("assistant: undelivered logical input: %v", err)
		return nil, false
	}
	return logicalrow.UndeliveredMessages(s.lang(ctx), rows, logicalInputDeliveryDeadline), true
}

// logicalQueuedMessage is the bubble a send that was just queued shows at once: the same message the row carries
// from the next snapshot on. A failed read leaves it as plainly queued, never as delivered.
func (s *Service) logicalQueuedMessage(ctx context.Context, machine, session, id string) proto.UndeliveredMessage {
	lang := s.lang(ctx)
	fallback := proto.UndeliveredMessage{ID: id, At: time.Now().UTC(), State: proto.UndeliveredWaiting, Reason: proto.UndeliveredQueued}
	fallback.Since, fallback.Error = fallback.At, logicalrow.UndeliveredLine(lang, fallback.Reason)
	views, ok := s.logicalUndeliveredViews(ctx)
	if !ok {
		return fallback
	}
	for _, m := range views[[2]string{machine, session}] {
		if m.ID == id {
			return m
		}
	}
	return fallback
}

// A terminal failure remains visible without overriding the live conversation state.
func logicalDeliveryState(row proto.Session) string {
	return logicalrow.DeliveryState(&row)
}

// logicalOwnerAction is Retry (retry) or Delete on message msg of conversation session when it is a logical
// conversation's expired input. False when no logical conversation holds it: the route goes on as before.
func (s *Service) logicalOwnerAction(w http.ResponseWriter, r *http.Request, session, msg string, retry bool) bool {
	store, ok := s.store().(logicalInputDeadlineStore)
	if !ok {
		return false
	}
	machines, err := store.ConversationInputOwners(r.Context(), session, msg)
	if err != nil || len(machines) == 0 {
		return false
	}
	machine := r.URL.Query().Get("machine_id")
	if machine == "" && len(machines) == 1 {
		machine = machines[0]
	}
	owned := false
	for _, m := range machines {
		owned = owned || m == machine
	}
	if !owned || !s.models().KeepsPickOn(r.Context(), session, machine) {
		apierr.Write(w, http.StatusNotFound, errors.New("no such message"))
		return true
	}
	action := "delete"
	if retry {
		action = "retry"
	}
	actor, _ := json.Marshal(models.RequestActor(r))
	changed, err := store.ResolveExpiredConversationInput(r.Context(), machine, session, msg, string(actor), retry)
	switch {
	case errors.Is(err, db.ErrConversationEpoch):
		apierr.Write(w, http.StatusConflict, errors.New(i18n.T(s.lang(r.Context()), "assistant-undelivered.not_expired")))
		return true
	case errors.Is(err, db.ErrConversationSwitchBusy):
		apierr.Write(w, http.StatusConflict, errors.New(i18n.T(s.lang(r.Context()), "assistant-undelivered.sending_now")))
		return true
	case err != nil:
		s.logf("assistant: owner %s of input %s in %s: %v", action, short(msg), short(session), err)
		apierr.Write(w, http.StatusInternalServerError, errors.New(i18n.T(s.lang(r.Context()), "assistant-undelivered.not_saved")))
		return true
	}
	if changed {
		s.logf("assistant: owner %s on expired input %s of %s/%s", action, short(msg), machine, short(session))
		s.logicalChanged()
		s.publishSoon()
		s.historyWake() // a retried input drains now
	}
	apierr.WriteJSON(w, logicalOwnerActionReply{OK: true, Repeated: !changed})
	return true
}

// logicalOwnerActionReply answers Retry / Delete on a logical input; Repeated: it had already taken effect, and
// nothing was done again (a double tap sends nothing twice).
type logicalOwnerActionReply struct {
	OK       bool `json:"ok"`
	Repeated bool `json:"repeated,omitempty"`
}

// logicalDeliveredLater is a send's "delivered" when its manager holds the message to send later: the value the hub's
// kept answers use (hub/send.go laterBody), which every client draws as the row's undelivered bubble.
const logicalDeliveredLater = "later"

// logicalQueuedReply answers a send the logical queue took (or had already). Delivered and Undelivered are set while
// it has not gone in: the bubble the sender draws at once.
type logicalQueuedReply struct {
	OK            bool                      `json:"ok"`
	Queued        bool                      `json:"queued"`
	QueuedDurable bool                      `json:"queued_durable,omitempty"`
	Duplicate     bool                      `json:"duplicate"`
	SessionID     wireids.SessionID         `json:"session_id"`
	ClientMsgID   wireids.ClientMsgID       `json:"client_msg_id"`
	Delivered     string                    `json:"delivered,omitempty"`
	Undelivered   *proto.UndeliveredMessage `json:"undelivered,omitempty"`
}
