// Package handoffstats is the hand-off latency read (#22427, #22428; docs/assistant/assistant.md "Hand-off latency"):
// how long work handed to a conversation waits for that conversation's first action on it, per day and kind. A
// hand-off is one of
//
//   - "return" and "decision": a supervision signal of that custody class (custody.Class), from when it arose to the
//     delivery of the supervision message that carries it;
//   - "send": a waking conversation_send, from when it was sent to its delivery;
//   - "kept": a message conversation_send kept without waking its receiver (assistant/keptwatch), from when it was
//     sent to the delivery of the message it went in with.
//
// The first action is that delivery: the receiver's next turn starts with it. Each taken hand-off is a work event
// (TakenEvent) carrying only its kind and when it was handed off (Detail); a kept message that left unread is one too
// (DroppedEvent). What still waits is read from the running manager's own queues (Pending). Nothing records or returns
// any words, title, task or conversation: the read is counts and seconds, so a read-only device may have it.
//
// GET /api/v1/assistant/handoff-latency?days=14&tz=<IANA zone> (Handler) answers one row per day and kind that has
// anything, newest day first: the hand-offs taken (samples) and their median, P90 and longest wait in seconds, the
// ones still pending, and the kept messages that left unread (dropped).
//
//persona:layer application
package handoffstats

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The work events a hand-off leaves, and the kinds of hand-off.
const (
	TakenEvent   = "handoff_taken"
	DroppedEvent = "handoff_dropped"

	Return   = "return"
	Decision = "decision"
	Send     = "send"
	Kept     = "kept"
)

const (
	// daysDefault and daysMax bound the read: work events are kept 30 days.
	daysDefault = 14
	daysMax     = 30
	// roleReadOnly is the role the hub relays for a read-only verification session (hub/readonly_sessions.go);
	// roleFull a full device's ("" too: a request the hub did not mark).
	roleReadOnly = "readonly"
	roleFull     = "full"
)

// kinds is the order a day's rows go in.
var kinds = []string{Return, Decision, Send, Kept}

// EventKinds are the work event kinds the read takes.
func EventKinds() []string { return []string{TakenEvent, DroppedEvent} }

// KindOf is the hand-off kind of a signal of class c that goes out at once: "return" for Return, else "decision".
func KindOf(c custody.Class) string {
	if c == custody.ClassReturn() {
		return Return
	}
	return Decision
}

// Detail is the work event detail of a hand-off of kind made at handed: the kind and the time, nothing else.
func Detail(kind string, handed time.Time) map[string]any {
	return map[string]any{"kind": kind, "handed_at": handed.UTC().Format(time.RFC3339Nano)}
}

// Pending is one hand-off still waiting: its kind and when it was handed off.
type Pending struct {
	kind string
	at   time.Time
}

// NewPending is a hand-off of kind, made at at, still waiting.
func NewPending(kind string, at time.Time) Pending { return Pending{kind: kind, at: at} }

// EventStore is what the read needs of the work store.
type EventStore interface {
	WorkEventsBetween(ctx context.Context, since, until time.Time, kinds []string) ([]db.WorkEvent, error)
}

// Report is the read's answer; it leaves as JSON.
type Report struct {
	days int
	zone string
	rows []dayKind
}

// dayKind is one day's hand-offs of one kind, as the answer writes it.
type dayKind struct {
	Date          string `json:"date"` // YYYY-MM-DD in the answer's zone
	Kind          string `json:"kind"`
	Samples       int    `json:"samples"`
	MedianSeconds int64  `json:"median_seconds"`
	P90Seconds    int64  `json:"p90_seconds"`
	MaxSeconds    int64  `json:"max_seconds"`
	Pending       int    `json:"pending"`
	Dropped       int    `json:"dropped"`
}

// MarshalJSON writes r as {"days", "zone", "rows"}; no rows is an empty list.
func (r Report) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Days int       `json:"days"`
		Zone string    `json:"zone"`
		Rows []dayKind `json:"rows"`
	}{r.days, r.zone, r.rows})
}

// Summarize buckets events (TakenEvent and DroppedEvent) and pending by the day, in loc, they were handed off, from the
// start of since's day through now. Events of other kinds, of an unknown hand-off kind, or without a readable hand-off
// time are left out, and a wait is never negative. Rows go newest day first, then in kinds' order; an empty window
// answers no rows.
func Summarize(days int, since, now time.Time, loc *time.Location, events []db.WorkEvent, pending []Pending) Report {
	out := Report{days: days, zone: loc.String(), rows: []dayKind{}}
	start := since.In(loc)
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	type bucket struct {
		waits            []int64
		pending, dropped int
	}
	buckets := map[[2]string]*bucket{}
	at := func(handed time.Time, kind string) *bucket {
		if handed.Before(start) || handed.After(now) || !slices.Contains(kinds, kind) {
			return nil
		}
		k := [2]string{handed.In(loc).Format(time.DateOnly), kind}
		if buckets[k] == nil {
			buckets[k] = &bucket{}
		}
		return buckets[k]
	}
	for _, e := range events {
		kind, _ := e.Detail["kind"].(string)
		raw, _ := e.Detail["handed_at"].(string)
		handed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || e.Kind != TakenEvent && e.Kind != DroppedEvent {
			continue
		}
		if b := at(handed, kind); b != nil && e.Kind == TakenEvent {
			b.waits = append(b.waits, int64(math.Round(max(0, e.At.Sub(handed).Seconds()))))
		} else if b != nil {
			b.dropped++
		}
	}
	for _, p := range pending {
		if b := at(p.at, p.kind); b != nil {
			b.pending++
		}
	}
	for k, b := range buckets {
		row := dayKind{Date: k[0], Kind: k[1], Samples: len(b.waits), Pending: b.pending, Dropped: b.dropped}
		if n := len(b.waits); n > 0 {
			slices.Sort(b.waits)
			row.MedianSeconds = b.waits[nearestRank(n, 0.5)]
			row.P90Seconds = b.waits[nearestRank(n, 0.9)]
			row.MaxSeconds = b.waits[n-1]
		}
		out.rows = append(out.rows, row)
	}
	slices.SortFunc(out.rows, func(a, b dayKind) int {
		if c := cmp.Compare(b.Date, a.Date); c != 0 {
			return c
		}
		return cmp.Compare(slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind))
	})
	return out
}

// nearestRank is the index of the q quantile of n sorted values by the nearest-rank method.
func nearestRank(n int, q float64) int {
	return min(n-1, max(0, int(math.Ceil(q*float64(n)))-1))
}

// reader: a full device (or a request the hub did not mark) or a read-only session may read the counts; an
// extension may not.
func reader(r *http.Request) bool {
	role := r.Header.Get(assistantwire.RoleHeader)
	return role == "" || role == roleFull || role == roleReadOnly
}

// Handler serves the read: ?days=14 (the default; at most 30, as long as the events are kept) &tz=<IANA zone>
// (default: zone, the owner's). store is the work store: nil reads no events (a manager without a database), and one
// that cannot read events answers 503. pending is what still waits.
func Handler(zone func(context.Context) *time.Location, store func() any, pending func(context.Context) []Pending) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !reader(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("only a full device or a read-only session reads the hand-off latency"))
			return
		}
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days <= 0 || days > daysMax {
			days = daysDefault
		}
		loc := zone(r.Context())
		if tz := r.URL.Query().Get("tz"); tz != "" {
			l, err := time.LoadLocation(tz)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, errors.New("tz is not a known time zone"))
				return
			}
			loc = l
		}
		now := time.Now().In(loc)
		since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(days - 1))
		var events []db.WorkEvent
		if raw := store(); raw != nil {
			st, ok := raw.(EventStore)
			if !ok {
				apierr.Write(w, http.StatusServiceUnavailable, errors.New("the work store cannot read events"))
				return
			}
			var err error
			if events, err = st.WorkEventsBetween(r.Context(), since, now, EventKinds()); err != nil {
				apierr.Write(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		apierr.WriteJSON(w, Summarize(days, since, now, loc, events, pending(r.Context())))
	}
}
