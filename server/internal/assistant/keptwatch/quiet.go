package keptwatch

import (
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// External quiet notes (POST /api/v1/assistant/conversations/{id}/quiet-messages, the node CLI) are kept for their
// receiver like any conversation_send with wake: false. RateBook holds their sliding-window limits, Text and Title
// clean what a caller sent, and the carry keys name the reservations a delivery takes the kept messages under.

const (
	// RatePairMax is how many notes one caller may post to one conversation in RateWindow; RateCallerMax how many
	// in all.
	RatePairMax   = 15
	RateCallerMax = 30
	// RateWindow is the sliding window of the limits.
	RateWindow = 10 * time.Minute
)

// RateBook holds the in-memory sliding-window limits for external quiet notes. The zero RateBook is ready.
type RateBook struct {
	mu     sync.Mutex
	pair   map[[2]string][]time.Time
	caller map[string][]time.Time
	now    func() time.Time // nil: time.Now
}

// RateToken is one accepted post, to refund when it is not kept after all.
type RateToken struct {
	caller, target string
	at             time.Time
}

// SetClock makes b read now (tests); nil reads time.Now.
func (b *RateBook) SetClock(now func() time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// Clock is now in UTC, as b reads it.
func (b *RateBook) Clock() time.Time {
	b.mu.Lock()
	now := b.now
	b.mu.Unlock()
	if now != nil {
		return now().UTC()
	}
	return time.Now().UTC()
}

func pruneWindow(times []time.Time, cutoff time.Time) []time.Time {
	keep := times[:0]
	for _, t := range times {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	return keep
}

// retrySeconds is how long, in whole seconds and at least one, until the oldest post in the window leaves it.
func retrySeconds(oldest, now time.Time) int {
	wait := oldest.Add(RateWindow).Sub(now)
	if wait <= 0 {
		return 1
	}
	return max(1, int((wait+time.Second-1)/time.Second))
}

// Reserve takes one post by callerKey to targetID at now: its token, or, past a limit, the seconds to wait and true.
func (b *RateBook) Reserve(callerKey, targetID string, now time.Time) (RateToken, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cutoff := now.Add(-RateWindow)
	if b.pair == nil {
		b.pair = map[[2]string][]time.Time{}
	}
	if b.caller == nil {
		b.caller = map[string][]time.Time{}
	}
	pk := [2]string{callerKey, targetID}
	pt := pruneWindow(b.pair[pk], cutoff)
	if len(pt) == 0 {
		delete(b.pair, pk)
	} else {
		b.pair[pk] = pt
	}
	ct := pruneWindow(b.caller[callerKey], cutoff)
	if len(ct) == 0 {
		delete(b.caller, callerKey)
	} else {
		b.caller[callerKey] = ct
	}
	if len(pt) >= RatePairMax {
		return RateToken{}, retrySeconds(pt[0], now), true
	}
	if len(ct) >= RateCallerMax {
		return RateToken{}, retrySeconds(ct[0], now), true
	}
	b.pair[pk] = append(pt, now)
	b.caller[callerKey] = append(ct, now)
	return RateToken{caller: callerKey, target: targetID, at: now}, 0, false
}

// Refund gives back the post tok took; the zero token refunds nothing.
func (b *RateBook) Refund(tok RateToken) {
	if tok.at.IsZero() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	dropOne := func(list []time.Time, at time.Time) []time.Time {
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Equal(at) {
				return append(list[:i], list[i+1:]...)
			}
		}
		return list
	}
	pk := [2]string{tok.caller, tok.target}
	if pt := dropOne(b.pair[pk], tok.at); len(pt) == 0 {
		delete(b.pair, pk)
	} else {
		b.pair[pk] = pt
	}
	if ct := dropOne(b.caller[tok.caller], tok.at); len(ct) == 0 {
		delete(b.caller, tok.caller)
	} else {
		b.caller[tok.caller] = ct
	}
}

// Text is a note's text with line breaks made "\n", control characters but newlines and tabs dropped, and trimmed.
func Text(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// Title is a sender title on one line: control characters made spaces, runs of space made one.
func Title(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Expiry is t as a receipt says when a kept note expires: RFC 3339 in UTC; "" for none.
func Expiry(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// CarryKey names the reservation a delivery to conversation to under delivery ID once takes kept messages under. JSON
// strings are safe as Postgres jsonb keys, unlike a NUL separator.
func CarryKey(to, once string) string {
	identity, _ := json.Marshal([2]string{to, once})
	return string(identity)
}

// OwnerOnce scopes an app message's client_msg_id among the delivery IDs, so it never collides with a manager
// assistant.send once_id; "" for none.
func OwnerOnce(clientMsgID string) string {
	if clientMsgID == "" {
		return ""
	}
	return "owner:" + clientMsgID
}

// IsOwnerCarryKey: key names an owner send's reservation (OwnerOnce).
func IsOwnerCarryKey(key string) bool {
	var pair [2]string
	return json.Unmarshal([]byte(key), &pair) == nil && strings.HasPrefix(pair[1], "owner:")
}
