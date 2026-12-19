package hubttft

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/telemetry"
)

// Timing is one send's phase timings from the hub's receipt on (the hub's clientops.go, send.go): each phase is logged
// as a send_timing line and handed to telemetry (SendPhase) for the feedback and execution latencies and the send's
// spans. Telemetry tells sends apart by the Timing itself, so every send is traced, with a client message id or not,
// and nothing of it leaves the process for that. A nil Timing marks nothing.
type Timing struct {
	log   *log.Logger
	id    string
	start time.Time // when the hub received the message, a client operation's at its admission: latencies count from it
	sent  time.Time // when the send handler took the message: what delivery recovery compares transcript lines with
	// origin: the request that brought the message, whose trace the send's spans join when the hub continued its
	// caller's (telemetry.Request), and id
	origin telemetry.SendOrigin
}

// NewTiming starts the timing of a send at start: id is the trace its lines carry (proto.SendTraceID of the client's
// message id), log where they are written (nil: nowhere).
func NewTiming(log *log.Logger, id string, start time.Time) *Timing {
	return &Timing{log: log, id: id, start: start, sent: start}
}

// Mark notes that the send reached phase, ok or not, with the time since its start: in the log, and to telemetry.
func (t *Timing) Mark(phase string, ok bool) {
	if t == nil {
		return
	}
	elapsed := time.Since(t.start)
	if t.log != nil {
		t.log.Printf("send_timing trace=%s phase=%s elapsed_ms=%d ok=%t", t.id, phase, elapsed.Milliseconds(), ok)
	}
	telemetry.SendPhase(t, t.origin, phase, elapsed, ok)
}

// Trace is the send's span as a traceparent once it went ahead, while it is traced and sampled (telemetry.SendTrace);
// "" otherwise and for a nil Timing. The hub's call handing the send to its node carries it (rpc.WithTrace), so the
// node's part of the send shows in the same trace.
func (t *Timing) Trace() string {
	if t == nil {
		return ""
	}
	return telemetry.SendTrace(t)
}

// Begin is r's send timing and r carrying it: the one r carries already (a client operation's message, timed from its
// admission on), now Sent at start, or a new one started at start, whose spans join r's trace when it has one.
func Begin(r *http.Request, log *log.Logger, id string, start time.Time) (*Timing, *http.Request) {
	if t := TimingOf(r.Context()); t != nil {
		t.sent = start
		return t, r
	}
	t := NewTiming(log, id, start)
	t.origin = telemetry.SendFrom(r.Context(), id)
	return t, r.WithContext(WithTiming(r.Context(), t))
}

// Admitted is r's send timing when a client operation, a message or not, was admitted at start (clientops.go), and r
// carrying it: a message's, timed from its admission on, which it marks as started; nil and r for any other.
// clientMsgID is the client's message id, which the lines carry only as proto.SendTraceID.
func Admitted(r *http.Request, log *log.Logger, message bool, clientMsgID string, start time.Time) (*Timing, *http.Request) {
	if !message {
		return nil, r
	}
	t, r := Begin(r, log, proto.SendTraceID(clientMsgID), start)
	t.Mark("admission_started", true)
	return t, r
}

// Received is r's send timing as the send handler took the message at start (send.go), marked hub_received, and r
// carrying it: a client operation's from its admission on (Admitted), or a new one.
func Received(r *http.Request, log *log.Logger, clientMsgID string, start time.Time) (*Timing, *http.Request) {
	t, r := Begin(r, log, proto.SendTraceID(clientMsgID), start)
	t.Mark("hub_received", true)
	return t, r
}

// Start is when the hub received the message, from a client operation's admission on: the latencies count from it.
func (t *Timing) Start() time.Time { return t.start }

// Sent is when the send handler took the message (send.go's started, however long an admission took before it):
// uncertain delivery's recovery compares the transcript's lines with it. For a send that was no client operation's
// message it is Start.
func (t *Timing) Sent() time.Time { return t.sent }

type timingKey struct{}

// WithTiming is ctx carrying the send's t, for the parts of the send that only get the context.
func WithTiming(ctx context.Context, t *Timing) context.Context {
	return context.WithValue(ctx, timingKey{}, t)
}

// TimingOf is the Timing ctx carries, nil without one.
func TimingOf(ctx context.Context) *Timing {
	t, _ := ctx.Value(timingKey{}).(*Timing)
	return t
}
