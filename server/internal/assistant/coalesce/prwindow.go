package coalesce

import (
	"sync"
	"time"
)

// PR event announcement coalescing for the same pull request observed by two independent channels: the
// periodic PR-status router and the Inbox auto-forward / parked fallback. Both can report the same head
// within seconds, producing two audit feed rows and two supervision rounds (#34981).
//
// PRWindow is a bounded, TTL-evicted in-memory gate. Its Decide is the only policy: the first announcement
// of a PR scope emits; a second channel's echo inside the dedup window, or a rapid repeat of non-terminal
// parked churn inside the debounce window, is coalesced. Urgent transitions (terminal, conflict, actionable
// review) always pass a fresh observation immediately; only an exact/echo duplicate is withheld, so the event
// is still announced once and is never delayed.

// PRDedupWindow is how long the same PR event announced by one channel suppresses the other channel's echo.
const PRDedupWindow = 2 * time.Minute

// PRChurnWindow is the short horizon over which repeated non-terminal status churn on a parked PR collapses.
const PRChurnWindow = 30 * time.Second

// prWindowMaxScopes bounds the map by the number of distinct (to-do, PR) scopes.
const prWindowMaxScopes = 4096

// prClaimsPerScope bounds the recent-claim ring of one scope.
const prClaimsPerScope = 16

// PRSource names the channel that observed a PR event. It is a closed set: the zero value is no source and
// callers use the PRSourceStatus / PRSourceInbox values.
type PRSource struct{ name string }

var (
	// PRSourceStatus is the periodic PR-status routing path (pr_status_route.go).
	PRSourceStatus = PRSource{name: "pr_status"}
	// PRSourceInbox is the Inbox auto-forward / parked fallback path (inbox_forward.go).
	PRSourceInbox = PRSource{name: "inbox_forward"}
)

// String names the source for logs and tests.
func (s PRSource) String() string {
	if s.name == "" {
		return "unknown"
	}
	return s.name
}

// PRClass is the coarse, urgency-aware class of a PR announcement. It is a closed set; callers use the
// PRClass* values rather than constructing one.
type PRClass struct{ name string }

var (
	// PRClassTerminal is merged or closed: always immediate.
	PRClassTerminal = PRClass{name: "terminal"}
	// PRClassConflict is a merge-conflict state change: always immediate.
	PRClassConflict = PRClass{name: "conflict"}
	// PRClassReview is a changes-requested or otherwise actionable review: always immediate.
	PRClassReview = PRClass{name: "review"}
	// PRClassCI is a CI failure: the leading observation emits, rapid repeats coalesce.
	PRClassCI = PRClass{name: "ci"}
	// PRClassFeedback is a comment / review-batch announcement.
	PRClassFeedback = PRClass{name: "feedback"}
	// PRClassStatus is generic non-terminal status churn, the main debounce target.
	PRClassStatus = PRClass{name: "status"}
)

// String names the class for logs and tests.
func (c PRClass) String() string {
	if c.name == "" {
		return "unknown"
	}
	return c.name
}

// Immediate reports whether the class must never wait for the churn debounce. A fresh observation of an
// immediate class emits on its first sight; only a duplicate echo is withheld.
func (c PRClass) Immediate() bool {
	switch c {
	case PRClassTerminal, PRClassConflict, PRClassReview:
		return true
	default:
		return false
	}
}

// Churnable reports whether repeated same-class observations are coarse PR-status churn worth collapsing on a
// parked to-do. Review/comment feedback is not churn: each comment or review carries its own identity and a new
// one must always pass, while the cross-channel duplicate rule still removes the same event's echo.
func (c PRClass) Churnable() bool {
	return c == PRClassStatus || c == PRClassCI
}

// ClassifyInboxPR derives the urgency class from the coarse cached PR facts the Inbox channel can read. It is the
// neutral counterpart of the PR-status router's kind mapping: merged/closed are terminal, a conflict is urgent, a
// changes-requested review is actionable, and a failed check is churnable CI; anything else is feedback.
func ClassifyInboxPR(state, review, checks string, conflicts bool) PRClass {
	switch {
	case state == "merged" || state == "closed":
		return PRClassTerminal
	case conflicts:
		return PRClassConflict
	case review == "changes_requested":
		return PRClassReview
	case checks == "failure":
		return PRClassCI
	default:
		return PRClassFeedback
	}
}

// PRKey is the correlation scope: one to-do's observation of one PR. The head SHA is carried by the
// observation and tracked inside the scope, because a new head is a new event stream.
type PRKey struct {
	todoID string
	prURL  string // normalized by the caller
}

// NewPRKey builds a correlation key from the to-do id and the normalized PR URL.
func NewPRKey(todoID, prURL string) PRKey {
	return PRKey{todoID: todoID, prURL: prURL}
}

// String renders the stable key for diagnostics.
func (k PRKey) String() string {
	return k.todoID + "\x00" + k.prURL
}

// PRObservation is one announcement request. At is the caller's observation time so decisions are
// deterministic in tests; production passes time.Now. Use NewPRObservation and the With* refinements.
type PRObservation struct {
	key     PRKey
	headSHA string
	class   PRClass
	// eventID is the fine identity within a class (review id, check digest, …). Empty when the channel
	// only knows the coarse PR state.
	eventID string
	source  PRSource
	// parked marks a to-do parked on this PR, where rapid non-terminal churn is debounced.
	parked bool
	at     time.Time
}

// NewPRObservation builds an observation for key on headSHA, classified and sourced, observed at. The fine
// event identity and parked flag default to empty/false; refine them with WithEventID and WithParked.
func NewPRObservation(key PRKey, headSHA string, class PRClass, source PRSource, at time.Time) PRObservation {
	return PRObservation{key: key, headSHA: headSHA, class: class, source: source, at: at}
}

// WithEventID returns a copy carrying the fine within-class event identity.
func (o PRObservation) WithEventID(eventID string) PRObservation {
	o.eventID = eventID
	return o
}

// WithParked returns a copy marked as observed on a parked to-do.
func (o PRObservation) WithParked(parked bool) PRObservation {
	o.parked = parked
	return o
}

// Verdict is the gate's decision. It is a closed set; callers compare against the Verdict* values.
type Verdict struct{ name string }

var (
	// VerdictEmit means the caller should announce the event (audit row and/or wake).
	VerdictEmit = Verdict{name: "emit"}
	// VerdictDuplicate means the same event was already announced, possibly by the other channel.
	VerdictDuplicate = Verdict{name: "duplicate"}
	// VerdictCoalesced means a repeated non-terminal parked-churn observation inside the debounce window.
	VerdictCoalesced = Verdict{name: "coalesced"}
)

// String names the verdict for logs and tests.
func (v Verdict) String() string {
	if v.name == "" {
		return "emit"
	}
	return v.name
}

type prClaim struct {
	class   PRClass
	eventID string
	source  PRSource
	at      time.Time
}

type prScope struct {
	head      string
	lastSeen  time.Time
	claims    []prClaim
	lastChurn map[PRClass]time.Time
}

// PRWindow is a concurrency-safe bounded coalescing gate. The zero value is ready to use. It must not be
// copied after first use.
type PRWindow struct {
	mu     sync.Mutex
	scopes map[PRKey]*prScope
}

// Decide records obs and reports whether it should be announced. Expired scopes and claims are evicted on
// access; the map is capped so a long-running hub cannot grow it without bound.
func (w *PRWindow) Decide(obs PRObservation) Verdict {
	if obs.at.IsZero() {
		obs.at = time.Now()
	}
	if obs.key.todoID == "" || obs.key.prURL == "" {
		// An unkeyed observation cannot be correlated: never suppress it.
		return VerdictEmit
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	scope := w.beginLocked(obs, obs.at)

	if v := scope.duplicateLocked(obs, obs.at); v != VerdictEmit {
		return v
	}

	// Rapid coarse status/CI churn on a parked PR collapses onto the first emission. Urgent classes and
	// identity-bearing review/comment feedback bypass the debounce; the duplicate check above still removes
	// an exact repeat or the other channel's echo.
	if obs.parked && obs.class.Churnable() {
		if last, ok := scope.lastChurn[obs.class]; ok && obs.at.Sub(last) < PRChurnWindow {
			return VerdictCoalesced
		}
		scope.lastChurn[obs.class] = obs.at
	}

	scope.addClaimLocked(obs, obs.at)
	w.evictIfNeededLocked(obs.at)
	return VerdictEmit
}

// Peek reports the verdict Decide would return for obs against the committed state WITHOUT recording it. It is
// the check half of a deliver-then-commit flow: a caller that must perform a delivery which can fail peeks first,
// and calls Commit only after the delivery is confirmed, so a failed attempt never writes the claim/churn that
// would suppress its own retry (#34981). Peek never mutates the window.
func (w *PRWindow) Peek(obs PRObservation) Verdict {
	if obs.at.IsZero() {
		obs.at = time.Now()
	}
	if obs.key.todoID == "" || obs.key.prURL == "" {
		return VerdictEmit
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	scope := w.scopes[obs.key]
	if scope == nil {
		return VerdictEmit
	}
	now := obs.at
	// An idle scope past the dedup horizon, or a new head, starts a fresh stream: nothing committed may suppress it.
	if !scope.lastSeen.IsZero() && now.Sub(scope.lastSeen) > PRDedupWindow {
		return VerdictEmit
	}
	if obs.headSHA != "" && scope.head != "" && obs.headSHA != scope.head {
		return VerdictEmit
	}
	if v := scope.duplicateLocked(obs, now); v != VerdictEmit {
		return v
	}
	if obs.parked && obs.class.Churnable() {
		if last, ok := scope.lastChurn[obs.class]; ok && now.Sub(last) < PRChurnWindow {
			return VerdictCoalesced
		}
	}
	return VerdictEmit
}

// Commit records obs as an announcement that was actually delivered. It is the record half paired with Peek and
// must run only after the caller's delivery succeeded. It records unconditionally: the delivery already happened,
// and a bounded claim/churn marker is what lets the next echo or repeat collapse.
func (w *PRWindow) Commit(obs PRObservation) {
	if obs.at.IsZero() {
		obs.at = time.Now()
	}
	if obs.key.todoID == "" || obs.key.prURL == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	scope := w.beginLocked(obs, obs.at)
	if obs.parked && obs.class.Churnable() {
		scope.lastChurn[obs.class] = obs.at
	}
	scope.addClaimLocked(obs, obs.at)
	w.evictIfNeededLocked(obs.at)
}

// beginLocked obtains the scope for obs and applies the idle-TTL and new-head resets, then prunes expired claims.
// It mutates only bookkeeping state shared by Decide and Commit. Caller holds w.mu.
func (w *PRWindow) beginLocked(obs PRObservation, now time.Time) *prScope {
	key := obs.key
	scope := w.scopes[key]
	if scope == nil {
		scope = &prScope{lastChurn: map[PRClass]time.Time{}}
		if w.scopes == nil {
			w.scopes = map[PRKey]*prScope{}
		}
		w.scopes[key] = scope
	}
	// A scope idle past the dedup horizon is stale; drop its claims and start fresh.
	if !scope.lastSeen.IsZero() && now.Sub(scope.lastSeen) > PRDedupWindow {
		scope.claims = nil
		scope.lastChurn = map[PRClass]time.Time{}
		scope.head = ""
	}
	scope.lastSeen = now

	// A new head is a new event stream: old-head claims must not suppress the new commit's events.
	if obs.headSHA != "" && scope.head != "" && obs.headSHA != scope.head {
		scope.claims = nil
		scope.lastChurn = map[PRClass]time.Time{}
	}
	if obs.headSHA != "" {
		scope.head = obs.headSHA
	}

	scope.pruneClaimsLocked(now)
	return scope
}

// duplicateLocked reports an exact same-identity repeat or the other channel's echo of the same PR-head
// announcement within the dedup window. The two channels classify the same forge event at different
// granularity, so a coarse, non-urgent incoming observation collapses against any recent other-channel claim
// on this head. An urgent incoming transition only collapses against the same urgent class: a CI claim must
// never swallow a fresh conflict, terminal or changes-requested transition. Caller holds w.mu.
func (s *prScope) duplicateLocked(obs PRObservation, now time.Time) Verdict {
	crossSource := obs.source.name != ""
	for _, c := range s.claims {
		if now.Sub(c.at) >= PRDedupWindow {
			continue
		}
		if c.class != obs.class {
			if crossSource && c.source != obs.source && !obs.class.Immediate() {
				return VerdictDuplicate
			}
			continue
		}
		if obs.eventID != "" && c.eventID == obs.eventID {
			return VerdictDuplicate
		}
		// A claim from the other channel for the same coarse PR class is the cross-path echo this window
		// exists to collapse. Same-channel repeats without a shared identity fall through to churn policy.
		if crossSource && c.source != obs.source {
			return VerdictDuplicate
		}
	}
	return VerdictEmit
}

func (s *prScope) pruneClaimsLocked(now time.Time) {
	if len(s.claims) == 0 {
		return
	}
	kept := s.claims[:0]
	for _, c := range s.claims {
		if now.Sub(c.at) < PRDedupWindow {
			kept = append(kept, c)
		}
	}
	s.claims = kept
}

func (s *prScope) addClaimLocked(obs PRObservation, now time.Time) {
	s.claims = append(s.claims, prClaim{class: obs.class, eventID: obs.eventID, source: obs.source, at: now})
	if len(s.claims) > prClaimsPerScope {
		s.claims = s.claims[len(s.claims)-prClaimsPerScope:]
	}
}

// evictIfNeededLocked removes the least-recently-seen scope once the cap is exceeded. Caller holds w.mu.
func (w *PRWindow) evictIfNeededLocked(now time.Time) {
	if len(w.scopes) <= prWindowMaxScopes {
		return
	}
	var oldestKey PRKey
	haveOldest := false
	var oldest time.Time
	for k, sc := range w.scopes {
		if !haveOldest || sc.lastSeen.Before(oldest) {
			oldestKey, oldest = k, sc.lastSeen
			haveOldest = true
		}
	}
	if haveOldest {
		delete(w.scopes, oldestKey)
	}
}

// Len reports the number of tracked scopes (tests and diagnostics).
func (w *PRWindow) Len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.scopes)
}

// Reset clears all state.
func (w *PRWindow) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.scopes = nil
}
