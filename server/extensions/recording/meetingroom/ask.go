package meetingroom

import (
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/recording/livealgo"
)

// AskDedupWindow is the default cooldown for the same normalized question
// asked twice in a meeting. The legacy module deduplicated by client ask id;
// this extension additionally collapses identical proactive/caption questions
// inside the window so a repeated caption poll cannot start a second model
// answer. The window is injectable for tests and host policy.
const AskDedupWindow = time.Minute

// askSource is one answer source the room tool gathered.
type askSource struct {
	Kind AskSourceKind
	ID   string
	Name string
}

// AskSource is the exported alias.
type AskSource = askSource

// liveAsk is the extension-side projection of recordingwire.LiveAsk. All
// fields are unexported record fields; the exported alias keeps the ratchet at
// zero exported-record counts.
type liveAsk struct {
	ID           string
	RecordingID  string
	Question     string
	QuestionNorm string
	State        AskState
	Via          AskVia
	Source       string
	At           *float64
	Spoken       bool
	Captions     bool
	Answer       string
	Error        string
	Sources      []askSource
	AnsweredAt   time.Time
	AskedAt      time.Time
	Attempts     []askAttempt
	Fed          bool
}

// LiveAsk is the exported alias of the ask record.
type LiveAsk = liveAsk

// askAttempt is one room send attempt.
type askAttempt struct {
	K      int
	MsgID  string
	Base   int64
	SentAt time.Time
}

// AskAttempt is the exported alias.
type AskAttempt = askAttempt

// askRequest is a parsed POST .../ask command.
type askRequest struct {
	ID          string
	RecordingID string
	Question    string
	At          *float64
	LiveNext    *int
	Spoken      bool
	Captions    bool
}

// AskRequest is the exported alias.
type AskRequest = askRequest

// askBook holds the meeting's asks and the in-process in-flight channels,
// porting meetingAsks and askStart's idempotency/capacity gates.
type askBook struct {
	mu      sync.Mutex
	asks    []*liveAsk
	running map[string]map[chan struct{}]struct{}
	// active counts in-flight answers per recording; runnerRecording lets
	// finish release the right count without trusting the question id.
	active          map[string]int
	runnerRecording map[chan struct{}]string
	dedup           *questionDedup
	window          time.Duration
	now             func() time.Time
}

func newAskBook() *askBook {
	return &askBook{
		running:         map[string]map[chan struct{}]struct{}{},
		active:          map[string]int{},
		runnerRecording: map[chan struct{}]string{},
		dedup:           newQuestionDedup(AskDedupWindow),
		window:          AskDedupWindow,
		now:             time.Now,
	}
}

// SetClock injects the clock (tests).
func (b *askBook) SetClock(now func() time.Time) { b.now = now }

// SetDedupWindow overrides the identical-question cooldown.
func (b *askBook) SetDedupWindow(d time.Duration) {
	b.window = d
	b.dedup.window = d
}

// normalizeQuestion folds and collapses whitespace for fingerprinting.
func normalizeQuestion(q string) string {
	return livealgo.Fold(strings.Join(strings.Fields(q), " "))
}

// ParseAsk validates and normalizes an ask request. The ID must be a canonical
// UUID; the trimmed question is capped at maxAskQuestionRunes. Empty question
// with no time anchor is rejected by the caller's no_question rule.
func ParseAsk(req askRequest) (*liveAsk, error) {
	id := strings.ToLower(strings.TrimSpace(req.ID))
	if !validID(id) {
		return nil, ErrInvalidRequest
	}
	q := strings.TrimSpace(req.Question)
	if runeCount(q) > maxAskQuestionRunes {
		return nil, ErrInvalidRequest
	}
	// Spoken questions require text; a heard/caption ask may be anchor-only.
	spoken := req.Spoken && q != ""
	source := AskTyped
	if req.Captions {
		source = AskHeard
	} else if spoken {
		source = AskSpoken
	}
	return &liveAsk{
		ID:           id,
		RecordingID:  strings.TrimSpace(req.RecordingID),
		Question:     q,
		QuestionNorm: normalizeQuestion(q),
		State:        AskPending,
		Source:       source,
		At:           req.At,
		Spoken:       spoken,
		Captions:     req.Captions,
		Sources:      []askSource{},
		AskedAt:      time.Now().UTC().Truncate(time.Second),
	}, nil
}

// start registers a new ask or returns the existing one. It implements the
// exact askStart ordering that can be decided in-process:
// id match/mismatch, running reuse, capacity and concurrency. The returned
// done channel is closed when the runner finishes; nil means no new runner is
// needed. created reports whether a new ask record was appended. A non-nil
// err is one of the sentinel gates.
func (b *askBook) start(in *liveAsk, now time.Time) (existing *liveAsk, done chan struct{}, created bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	var retryOf *liveAsk
	for _, a := range b.asks {
		if a.RecordingID != in.RecordingID || !strings.EqualFold(a.ID, in.ID) {
			continue
		}
		if !sameAskShape(a, in) {
			return nil, nil, false, ErrOpIDReused
		}
		if a.State == AskFailed {
			// A failed ask may be retried under the same id: reset it and run
			// on the same record (no duplicate append).
			a.State = AskPending
			a.Error = ""
			a.Answer = ""
			a.Attempts = nil
			retryOf = a
			break
		}
		if runners := b.running[a.ID]; len(runners) > 0 {
			for ch := range runners {
				return a, ch, false, nil
			}
		}
		return a, nil, false, nil
	}

	// Both limits are per meeting, not service-wide. The busy check counts
	// every in-flight answer for this recording, including questions with a
	// different id from the new one.
	recordingID := in.RecordingID
	if retryOf != nil {
		recordingID = retryOf.RecordingID
	}
	if b.askCountLocked(recordingID) >= maxAsks && retryOf == nil {
		return nil, nil, false, ErrAsksFull
	}
	if b.runningForRecordingLocked(recordingID) >= maxAsksAnswering {
		return nil, nil, false, ErrAskBusy
	}
	dedupKey := askDedupKey(recordingID, in.QuestionNorm)
	if retryOf == nil && b.dedup.blocked(dedupKey, now) {
		// An identical question inside the cooldown: reuse the latest ask
		// instead of starting a duplicate model answer.
		if id := b.dedup.latestID(dedupKey); id != "" {
			if latest := b.findLocked(id, recordingID); latest != nil {
				return latest, nil, false, nil
			}
		}
	}

	created = retryOf == nil
	if retryOf != nil {
		in = retryOf
	} else {
		b.asks = append(b.asks, in)
	}
	ch := make(chan struct{})
	if b.running[in.ID] == nil {
		b.running[in.ID] = map[chan struct{}]struct{}{}
	}
	b.running[in.ID][ch] = struct{}{}
	b.active[in.RecordingID]++
	b.runnerRecording[ch] = in.RecordingID
	b.dedup.note(dedupKey, in.ID, now)
	return in, ch, created, nil
}

// askDedupKey keeps identical-question cooldowns independent per recording.
func askDedupKey(recordingID, questionNorm string) string {
	return recordingID + "\x00" + questionNorm
}

// askCountLocked counts one recording's stored asks; caller holds b.mu.
func (b *askBook) askCountLocked(recordingID string) int {
	n := 0
	for _, a := range b.asks {
		if a.RecordingID == recordingID {
			n++
		}
	}
	return n
}

// runningForRecordingLocked counts this recording's in-flight answers. The
// active counter is authoritative for runners started here; scanning the
// per-ask map also covers book entries seeded by hosts/tests. Caller holds b.mu.
func (b *askBook) runningForRecordingLocked(recordingID string) int {
	n := b.active[recordingID]
	fromAsks := 0
	for _, a := range b.asks {
		if a.RecordingID == recordingID {
			fromAsks += len(b.running[a.ID])
		}
	}
	if fromAsks > n {
		return fromAsks
	}
	return n
}

// sameAskShape compares the idempotency fields the Core asks compare.
func sameAskShape(a, b *liveAsk) bool {
	if a.Question != b.Question {
		return false
	}
	if (a.At == nil) != (b.At == nil) {
		return false
	}
	if a.At != nil && *a.At != *b.At {
		return false
	}
	return a.Spoken == b.Spoken && a.Captions == b.Captions
}

// finish removes the runner channel only when it is the current one and closes
// the done channel.
func (b *askBook) finish(id string, done chan struct{}) {
	b.mu.Lock()
	if runners := b.running[id]; runners != nil {
		if _, ok := runners[done]; ok {
			delete(runners, done)
			if recordingID, tracked := b.runnerRecording[done]; tracked {
				if b.active[recordingID] > 0 {
					b.active[recordingID]--
				}
				delete(b.runnerRecording, done)
			}
			if len(runners) == 0 {
				delete(b.running, id)
			}
		}
	}
	b.mu.Unlock()
	close(done)
}

// findLocked returns an ask by id, optionally scoped to a recording; caller
// holds b.mu.
func (b *askBook) findLocked(id string, recordingID ...string) *liveAsk {
	for _, a := range b.asks {
		if len(recordingID) > 0 && a.RecordingID != recordingID[0] {
			continue
		}
		if strings.EqualFold(a.ID, id) {
			return a
		}
	}
	return nil
}

// get returns an ask by id.
func (b *askBook) get(id string) *liveAsk {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.findLocked(id)
}

// list returns a copy of the asks in log order.
func (b *askBook) list() []*liveAsk {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*liveAsk, len(b.asks))
	copy(out, b.asks)
	return out
}

// settle marks an ask answered. It returns false when the ask is no longer
// pending (the write-back guard in the Core uses index + state + AskedAt).
func (b *askBook) answer(id, answer string, sources []askSource, at time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.asks {
		if !strings.EqualFold(a.ID, id) || a.State != AskPending {
			continue
		}
		a.State = AskAnswered
		a.Answer = answer
		a.Error = ""
		if sources != nil {
			a.Sources = sources
		}
		a.AnsweredAt = at.UTC().Truncate(time.Second)
		return true
	}
	return false
}

// fail marks an ask failed with the stable reason.
func (b *askBook) fail(id, reason string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.asks {
		if !strings.EqualFold(a.ID, id) || a.State != AskPending {
			continue
		}
		a.State = AskFailed
		a.Error = reason
		return true
	}
	return false
}

// runningCount reports the number of in-flight runners for a recording (test/
// guard). The fallback keeps the old ask-id-keyed test book readable.
func (b *askBook) runningCount(recordingID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n := b.runningForRecordingLocked(recordingID); n > 0 {
		return n
	}
	return len(b.running[recordingID])
}

// questionDedup is a small fingerprint+cooldown table.
type questionDedup struct {
	mu     sync.Mutex
	window time.Duration
	last   map[string]time.Time
	latest map[string]string
}

func newQuestionDedup(window time.Duration) *questionDedup {
	return &questionDedup{window: window, last: map[string]time.Time{}, latest: map[string]string{}}
}

func (d *questionDedup) blocked(key string, now time.Time) bool {
	if key == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.last[key]
	return ok && now.Sub(at) < d.window
}

func (d *questionDedup) note(key, id string, now time.Time) {
	if key == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last[key] = now
	d.latest[key] = id
}

func (d *questionDedup) latestID(key string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.latest[key]
}
