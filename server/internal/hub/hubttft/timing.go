package hubttft

import (
	"context"
	"log"
	"net/http"
	"time"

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
	telemetry.SendPhase(t, phase, elapsed, ok)
}

// Begin is r's send timing and r carrying it: the one r carries already (a client operation's message, timed from its
// admission on), now Sent at start, or a new one started at start.
func Begin(r *http.Request, log *log.Logger, id string, start time.Time) (*Timing, *http.Request) {
	if t := TimingOf(r.Context()); t != nil {
		t.sent = start
		return t, r
	}
	t := NewTiming(log, id, start)
	return t, r.WithContext(WithTiming(r.Context(), t))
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
