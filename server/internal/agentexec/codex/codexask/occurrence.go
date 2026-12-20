package codexask

import "time"

// askKey identifies one question occurrence within the process-local node:
// the session id and the rollout call id.
type askKey struct {
	session string
	call    string
}

// askOccurrence is the process-local lifecycle identity of a timestamp-less
// rollout question. The last timestamp is kept after closure so an equal or
// backwards wall clock cannot make a reopened same-ID question reuse the
// answered occurrence.
type askOccurrence struct {
	at   time.Time
	open bool
}

// AskStamp is one open rollout ask as the occurrence book needs it: the call id
// and its rollout timestamp (zero for a timestamp-less question).
type AskStamp struct {
	call string
	at   time.Time
}

// NewAskStamp builds one ask stamp.
func NewAskStamp(call string, at time.Time) AskStamp { return AskStamp{call: call, at: at} }

// Call is the rollout call id.
func (s AskStamp) Call() string { return s.call }

// At is the rollout timestamp (zero when the question has none).
func (s AskStamp) At() time.Time { return s.at }

// StampResult is the assigned occurrence for a timestamp-less ask.
type StampResult struct {
	call      string
	at        time.Time
	synthetic bool
}

// Call is the stamped call id.
func (r StampResult) Call() string { return r.call }

// At is the assigned occurrence time.
func (r StampResult) At() time.Time { return r.at }

// Synthetic reports whether a process-local time was synthesized.
func (r StampResult) Synthetic() bool { return r.synthetic }

// AskOccurrenceBook stamps timestamp-less open questions with a monotonic
// process-local time and closes occurrences that disappeared from a scan. The
// node serializes scans with its card lock; the book itself is not internally
// synchronized.
type AskOccurrenceBook struct {
	occurrences map[askKey]askOccurrence
}

// Stamp applies one session's currently open asks and returns one result per
// input ask, aligned by index. Timestamped asks remove any stored occurrence
// and report Synthetic=false; timestamp-less asks get a monotonic synthetic
// time and are marked open. An occurrence absent from this scan is closed.
func (b *AskOccurrenceBook) Stamp(session string, asks []AskStamp, now time.Time) []StampResult {
	if b.occurrences == nil {
		b.occurrences = map[askKey]askOccurrence{}
	}
	results := make([]StampResult, len(asks))
	seen := map[askKey]bool{}
	for i, ask := range asks {
		key := askKey{session: session, call: ask.call}
		if !ask.at.IsZero() {
			delete(b.occurrences, key)
			results[i] = StampResult{call: ask.call}
			continue
		}
		occurrence, ok := b.occurrences[key]
		if !ok || !occurrence.open {
			previous := occurrence.at
			occurrence.at = now
			if ok && !now.After(previous) {
				occurrence.at = previous.Add(time.Nanosecond)
			}
		}
		occurrence.open = true
		b.occurrences[key] = occurrence
		results[i] = StampResult{call: ask.call, at: occurrence.at, synthetic: true}
		seen[key] = true
	}
	for key, occurrence := range b.occurrences {
		if key.session == session && occurrence.open && !seen[key] {
			occurrence.open = false
			b.occurrences[key] = occurrence
		}
	}
	return results
}

// ForgetSession drops every occurrence of a session that is no longer live.
func (b *AskOccurrenceBook) ForgetSession(session string) {
	for key := range b.occurrences {
		if key.session == session {
			delete(b.occurrences, key)
		}
	}
}

// SweepSessions drops every occurrence whose session is absent from live.
func (b *AskOccurrenceBook) SweepSessions(live map[string]bool) {
	for key := range b.occurrences {
		if !live[key.session] {
			delete(b.occurrences, key)
		}
	}
}

// Len reports the stored occurrence count (tests).
func (b *AskOccurrenceBook) Len() int { return len(b.occurrences) }
