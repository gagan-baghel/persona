package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/hub/todocreate"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// A to-do's relayed writes that keep an operation receipt (#10465, #11084): creating one, including its images;
// the answer to one of its asks, which a notification action or a phone that lost the reply asks again with the same
// X-Persona-Op-Id, gets the first reply back instead of a second effect or a 409 for the round it already ended; a
// message to the to-do on its conversation's route is not typed to its Agent twice. The id is the header
// (withClientOp, whose digest covers the path and the body), never the body; a request without it goes through as
// before. The manager decides the answer; the hub only keeps the reply. With an op id both are relayed as a send
// (forwardSend): a write the link lost while the manager had it may have been taken, so it is 502
// assistant_in_doubt, kept and replayed, never assistant_offline, which says nothing reached a manager and keeps no
// receipt.
//
// While such a write is under way the hub says how it stands (todo_send_state, docs/SUPER_RULES.md 5): processing as
// soon as it has claimed the op id, before the manager has the write (a message may wait for its Agent's computer, or
// for a new Agent to start), then how the relay ended. Like message_send_state for a session's message it is
// transport only: it never says what the to-do or its Agent is doing.

const (
	// todoAnswerOp is the receipt kind of an answer to a to-do's ask.
	todoAnswerOp = "todo_answer"
	// todoRouteOp is the receipt kind of a message to a to-do on its conversation's route.
	todoRouteOp = "todo_route"
	// todoCreateOp is the receipt kind of a Task creation or a legacy to-do with uploaded images.
	todoCreateOp = "todo_create"
)

// todoCreateImagesKey marks a create that really carries images, as decided by todocreate.Check.
type todoCreateImagesKey struct{}

// todoReceiptRoutes are the relayed to-do routes with a receipt, and the receipt's kind.
var todoReceiptRoutes = map[string]string{
	assistantwire.RouteTaskCreate:                     todoCreateOp,
	assistantwire.RouteTaskAnswerAsk:                  todoAnswerOp,
	"POST /api/v1/todos":                              todoCreateOp,
	"POST /api/v1/todos/{id}/asks/{ask}/answer":       todoAnswerOp,
	"POST /api/v1/assistant/conversations/{id}/route": todoRouteOp,
}

// todoRelayWait bounds how long the hub waits for the manager's answer to a to-do write under an op id. It is longer
// than the manager's own longest wait, a message that waits for a new Agent's start (six minutes) and then for its
// send (ninety seconds), so a slow start ends delivered rather than in doubt. Without an op id the plain relay's five
// minutes stay.
const todoRelayWait = 10 * time.Minute

// todoRelay relays a to-do write with a receipt, as a send, to the manager by names. A message on the conversation
// route without an op id, which is all an older app sends, goes as it always went. An image-less create goes through
// the plain relay too, even with an op id: the new receipt exists only for creates that actually carry images.
func (h *Hub) todoRelay(kind string, by ownerOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.owner(w, r, by)
		if !ok {
			return
		}
		if f, ok := r.Context().Value(todoFlightKey{}).(*todoFlight); ok {
			f.manager = id // whose answer a later todo.answer_delivery may settle (todoSettleOf)
		}
		_, withImages := r.Context().Value(todoCreateImagesKey{}).(bool)
		if (kind == todoRouteOp || kind == todoCreateOp) && (r.Header.Get("X-Persona-Op-Id") == "" || kind == todoCreateOp && !withImages) {
			h.forwardHTTP(w, r, id)
			return
		}
		h.forwardSend(w, r, id)
	}
}

// todoFlight is one claimed to-do write under an op id, as withTodoReceipt follows it: the to-do it names, the op id,
// the manager it went to (todoRelay), how the relay ended, and whether the receipt was stored.
type todoFlight struct {
	todo, op, manager string
	state             proto.MessageSendStatus
	stored            bool
}

// todoFlightKey carries a request's *todoFlight from withTodoReceipt's outer wrapper to the handler withClientOp runs.
type todoFlightKey struct{}

// withTodoReceipt gives next, a relayed to-do write, a receipt of kind under X-Persona-Op-Id. Once the receipt is
// claimed the relay no longer ends with the caller: a write the manager takes is recorded, and its reply kept, even
// when the phone stopped waiting. Only the claimed write says how it stands: a retry of its op id waits for the reply
// or gets it back (withClientOp) and sends nothing, so an older final state never follows a newer one. The final
// state goes out once withClientOp has stored the receipt and answered, so it never says more than a Check of the op
// id would: unknown when the receipt could not be stored.
func (h *Hub) withTodoReceipt(kind string, next http.HandlerFunc) http.HandlerFunc {
	claimed := h.withClientOp(kind, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), todoRelayWait)
		defer cancel()
		r = r.WithContext(ctx)
		f := ctx.Value(todoFlightKey{}).(*todoFlight)
		f.op, f.todo = strings.ToLower(r.Header.Get("X-Persona-Op-Id")), todoOfWrite(kind, r)
		if f.todo == "" { // it names no to-do: the manager refuses it
			next(w, r)
			return
		}
		h.todoSendState(f.todo, f.op, proto.MessageSendProcessing)
		seen := &keptRecorder{ResponseWriter: w}
		next(seen, r)
		f.state = todoSendOutcome(seen.status, seen.body)
	})
	return func(w http.ResponseWriter, r *http.Request) {
		if kind == todoCreateOp && r.Pattern != assistantwire.RouteTaskCreate {
			withImages, ok := todocreate.Check(w, r, busHTTPLimit)
			if !ok {
				return
			}
			if !withImages {
				next(w, r)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), todoCreateImagesKey{}, true))
		}
		if r.Header.Get("X-Persona-Op-Id") == "" {
			next(w, r)
			return
		}
		f := &todoFlight{state: proto.MessageSendUnknown} // a relay that never answered may have been taken
		defer func() {
			if f.todo == "" { // not claimed here, or about no to-do
				return
			}
			if !f.stored {
				f.state = proto.MessageSendUnknown
			}
			h.todoSendState(f.todo, f.op, f.state)
		}()
		ctx := context.WithValue(r.Context(), todoFlightKey{}, f)
		claimed(w, r.WithContext(context.WithValue(ctx, clientOpStoredKey{}, &f.stored)))
	}
}

// todoOfWrite is the to-do a write under a receipt is about: the path's for an answer, the body's todo_id, read as the
// manager reads it (the first JSON value), for a message on the conversation route ("" when it names none).
func todoOfWrite(kind string, r *http.Request) string {
	if kind != todoRouteOp {
		return r.PathValue("id")
	}
	raw, err := io.ReadAll(r.Body) // withClientOp has read it whole into memory already
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var in struct {
		TodoID string `json:"todo_id"`
	}
	if err != nil || json.NewDecoder(bytes.NewReader(raw)).Decode(&in) != nil {
		return ""
	}
	return in.TodoID
}

// todoSendOutcome is how a to-do write's relay ended, for its final todo_send_state and its receipt alike. Delivered on
// a 2xx: its Agent took the message, or the manager took the answer (one it recorded for the supervisor too, a 200 that
// says delivered "none"), except an answer the manager recorded whose way to its Agent is not settled yet (a 2xx that
// says delivered "pending", #25289): unknown until the manager says how it went (todo_answer_delivery). Failed only when the answer shows nothing was taken: it says delivered "none", it never
// reached a manager (assistant_offline, whose receipt is let go, so the op id may go again), or the request was refused
// before anything ran (400, 401, 403, 404 that say nothing of delivery). Anything else is unknown, since it may have
// been taken: 502 assistant_in_doubt, a manager's send_in_doubt (delivered "unknown", or "yes" for words typed before
// what followed failed), and a 409 or 502 that says nothing of delivery, which is all an older manager says (its
// conversation route answers 409 for a send whose result it does not know too); a newer one says delivered on every
// refusal of a to-do's write (spec/fixtures/todo-writes). The same op id gets the recorded answer back; only a new one
// could type it twice.
func todoSendOutcome(status int, body []byte) proto.MessageSendStatus {
	var out struct {
		Delivered string `json:"delivered"`
		Code      string `json:"code"`
	}
	_ = json.Unmarshal(body, &out)
	switch {
	case status >= 200 && status < 300 && out.Delivered == "pending": // recorded, not yet with its Agent (#25289)
		return proto.MessageSendUnknown
	case status == 0 || status >= 200 && status < 300:
		return proto.MessageSendDelivered
	case out.Delivered == "none" || out.Code == assistantwire.CodeAssistantOffline || out.Code == assistantwire.CodeTaskContractsUnavailable:
		return proto.MessageSendFailed
	case out.Delivered == "" && slices.Contains(todoRefusedBeforeRun, status):
		return proto.MessageSendFailed
	}
	return proto.MessageSendUnknown
}

// todoRefusedBeforeRun are the statuses a to-do write is refused with before anything runs: a body the manager does
// not take, a device that may not write, a to-do, ask or manager that is not there.
var todoRefusedBeforeRun = []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}

// todoReceiptState is the receipt state of a to-do write the relay answered: the same reading as its final
// todo_send_state, so the receipt never says failed for a write that may have been typed.
func todoReceiptState(status int, body []byte) string {
	switch todoSendOutcome(status, body) {
	case proto.MessageSendDelivered:
		return "done"
	case proto.MessageSendFailed:
		return "failed"
	}
	return "unknown"
}

// todoSettle is what the receipt of a to-do write keeps when its manager answered it as recorded but not yet with its
// Agent (delivered "pending", #25289): that manager, the answer's delivery_ref and the to-do the write named. The
// write stays unknown until the manager says how the delivery went (busTodoAnswerDelivery).
type todoSettle struct {
	Manager string `json:"manager"`
	Ref     string `json:"ref"`
	Todo    string `json:"todo"`
}

// todoSettleOf is the settle the receipt of r keeps for the manager's 2xx answer that says delivered "pending" with a
// delivery_ref; nil for any other answer, and for a write that was not claimed under an op id.
func todoSettleOf(r *http.Request, status int, body []byte) *todoSettle {
	f, _ := r.Context().Value(todoFlightKey{}).(*todoFlight)
	var out struct {
		Delivered string `json:"delivered"`
		Ref       string `json:"delivery_ref"`
	}
	if f == nil || f.todo == "" || f.manager == "" || status/100 != 2 || json.Unmarshal(body, &out) != nil || out.Delivered != "pending" || out.Ref == "" {
		return nil
	}
	return &todoSettle{Manager: f.manager, Ref: out.Ref, Todo: f.todo}
}

func init() { handleBusEvent(assistantwire.EventTodoAnswerDelivery, (*Hub).busTodoAnswerDelivery) }

// busTodoAnswerDelivery settles the receipts manager c answered with the delivery reference it names that are still
// unknown, by the rule the answer to the write itself would have had: delivered when its Agent has it, or when the
// supervisor has it (none, handed: a 200 that says delivered "none"); failed when the Agent's computer refused it
// before anything was typed (none alone). It tells each one's final todo_send_state. Only a manager may; one told
// again finds nothing left to settle. Off the bus's reader: it writes the receipts.
func (h *Hub) busTodoAnswerDelivery(c *busConn, params json.RawMessage) {
	var in assistantwire.TodoAnswerDelivery
	if c.ident.Role != bus.RoleManager || json.Unmarshal(params, &in) != nil || in.Ref == "" || in.Delivered != "yes" && in.Delivered != "none" {
		return
	}
	state, receipt := proto.MessageSendDelivered, "done"
	if in.Delivered == "none" && !in.Handed {
		state, receipt = proto.MessageSendFailed, "failed"
	}
	manager := c.ident.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		settled, err := h.store.SettleClientOps(ctx, []string{todoAnswerOp, todoRouteOp}, manager, in.Ref, receipt)
		if err != nil {
			h.logf("todo receipts: settle %s from %s: %v", in.Ref, manager, err)
			return
		}
		for _, op := range settled {
			h.todoSendState(op.Todo, op.ID, state)
		}
	}()
}

// todoSendState tells the full devices that asked for todo_send_state (client_hello or ?features=) where the write
// under op id op for to-do todo stands. Outside the event log: a phone that missed it reads the HTTP answer, or asks
// the op id again.
func (h *Hub) todoSendState(todo, op string, state proto.MessageSendStatus) {
	b, err := json.Marshal(proto.TodoSendState{Type: proto.TodoSendStateEventType, TodoID: wireids.TodoID(todo), ClientOpID: proto.ClientOpID(op), State: state, At: time.Now().UTC()})
	if err == nil {
		h.toFullWanting(proto.FeatureTodoSendState, b)
	}
}
