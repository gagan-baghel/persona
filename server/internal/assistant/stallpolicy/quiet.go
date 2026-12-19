package stallpolicy

import (
	"strings"
	"time"
)

// SingleMax is the longest window one report's quiet_until may declare after the
// report is received. A longer request is truncated to this.
const SingleMax = 2 * time.Hour

// CumulativeMax is the longest total silence one work round may buy through
// repeated renewals, counted from the first declaration. After it the Agent must
// produce real progress; renewals cannot extend the chain past it.
const CumulativeMax = 4 * time.Hour

// ParseDeclaration parses an optional quiet_until (RFC 3339) at now. It returns
// ok=false for an empty, unparseable or already-past value: the caller ignores
// the field and still accepts the report (a node queue may replay a stale
// declaration after a reconnect).
func ParseDeclaration(raw string, now time.Time) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	at = at.UTC()
	if !at.After(now) {
		return time.Time{}, false
	}
	return at, true
}

// Quiet is the persisted quiet state for one round.
type Quiet struct {
	until time.Time
	since time.Time
}

// NewQuiet builds the persisted state.
func NewQuiet(until, since time.Time) Quiet { return Quiet{until: until, since: since} }

// QuietFromPointers maps the ledger's nullable timestamps into the value object.
func QuietFromPointers(until, since *time.Time) Quiet {
	q := Quiet{}
	if until != nil {
		q.until = *until
	}
	if since != nil {
		q.since = *since
	}
	return q
}

func (q Quiet) Until() time.Time { return q.until }
func (q Quiet) Since() time.Time { return q.since }

// Renew applies a parsed declaration (requested, already validated as future) to
// the current state at now. Each declaration is capped to SingleMax from now and
// the whole chain is capped to CumulativeMax from the first declaration. A
// ceiling already in the past leaves the window inactive but keeps the anchor.
func Renew(cur Quiet, requested, now time.Time) Quiet {
	since := cur.since
	if since.IsZero() {
		since = now
	}
	until := requested
	if cap := now.Add(SingleMax); until.After(cap) {
		until = cap
	}
	if ceiling := since.Add(CumulativeMax); until.After(ceiling) {
		until = ceiling
	}
	return Quiet{until: until, since: since}
}

// Active reports whether a declared window still covers now. A nil or expired
// window never suppresses a signal.
func Active(until *time.Time, now time.Time) bool {
	return until != nil && until.After(now)
}

// ReportInput is the quiet portion of one report_to_supervisor call.
type ReportInput struct {
	present bool
	raw     string
	now     time.Time
	current Quiet
}

// NewReportInput builds the call input.
func NewReportInput(present bool, raw string, now time.Time, current Quiet) ReportInput {
	return ReportInput{present: present, raw: raw, now: now, current: current}
}

// ReportResult tells the root whether/how to write the ledger. Clear ends the
// active window (Until) early; the root must keep the cumulative anchor (Since),
// which only a new Agent round/resume resets.
type ReportResult struct {
	apply bool
	clear bool
	state Quiet
}

// ApplyReport interprets the optional quiet_until argument and applies the caps.
func ApplyReport(in ReportInput) ReportResult {
	if !in.present {
		return ReportResult{}
	}
	if strings.TrimSpace(in.raw) == "" {
		return ReportResult{apply: true, clear: true}
	}
	requested, ok := ParseDeclaration(in.raw, in.now)
	if !ok {
		// Stale or malformed declaration (a replayed queue report): ignore the field.
		return ReportResult{}
	}
	return ReportResult{apply: true, state: Renew(in.current, requested, in.now)}
}

func (r ReportResult) Apply() bool  { return r.apply }
func (r ReportResult) Clear() bool  { return r.clear }
func (r ReportResult) State() Quiet { return r.state }
