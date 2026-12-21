package screencard

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

// Readable reports a blocked terminal. Legacy sources predate capabilities.
func Readable(s proto.Session) bool {
	return s.Status == proto.StatusBlocked && hasTerminal(s)
}

func hasTerminal(s proto.Session) bool {
	return s.SourceKind == "" || s.Capabilities != nil && s.Capabilities.Terminal
}

// CanProbe also admits pane-less Claude sessions for a transcript-backed held
// message. Without that payload they must not produce a placeholder (#25972).
func CanProbe(s proto.Session) bool {
	return Readable(s) || s.Status == proto.StatusBlocked && s.Agent == "claude" && s.PaneID == ""
}

// AnswerOn pins a revision-checked answer to the pane that showed the dialog.
// A matching prompt in a different terminal is not the same occurrence.
func AnswerOn(row proto.Session, d *screen.Dialog, r proto.Resolution) (map[string]any, error) {
	params, err := Answer(row.SessionID, d, r)
	if err == nil && row.Agent == "codex" && row.PaneID != "" && d != nil && d.Rev != "" {
		params["codex_pane"] = row.PaneID
	}
	return params, err
}

// SameCapture rejects a delayed reply across a switch or transcript change,
// even on the first read when there is no pending occurrence to compare.
func SameCapture(before, after proto.Session) bool {
	return CanProbe(after) && before.Agent == after.Agent && before.PaneID == after.PaneID &&
		(before.Agent != "codex" || before.Rev == after.Rev)
}

// Rows keeps blocked sessions and live Codex panes that can confirm progress.
// A history-only duplicate cannot shadow a terminal.
func Rows(list []proto.Session) map[string]proto.Session {
	rows := map[string]proto.Session{}
	for i := range list {
		s := list[i]
		if CanProbe(s) || s.Agent == "codex" && s.PaneID != "" && hasTerminal(s) && !CanProbe(rows[s.SessionID]) {
			rows[s.SessionID] = s
		}
	}
	return rows
}

// Presence belongs to one Codex screen occurrence, including its answer or
// hand-back. A history scan can temporarily replace the blocked pane with a
// non-terminal row. The fleet lock serializes observations and expiry.
type Presence struct {
	pane         string
	rev          int64
	missingSince time.Time
}

// Watch leaves other agents' immediate withdrawal policy unchanged.
func Watch(s proto.Session) *Presence {
	if s.Agent != "codex" {
		return nil
	}
	return &Presence{pane: s.PaneID, rev: s.Rev}
}

// Gone consumes the current row or its zero value on a miss. An advancing
// transcript on a live pane confirms progress. Status alone can flicker.
// Check the deadline before recovery, including for a dismissed occurrence
// that has no pending card for the periodic sweep to visit.
func (p *Presence) Gone(row proto.Session, now time.Time) bool {
	if p == nil {
		return !CanProbe(row)
	}
	if p.Expired(now) || row.SessionID != "" && (row.Agent != "codex" || row.PaneID != p.pane) {
		return true
	}
	if Readable(row) {
		p.missingSince = time.Time{}
		p.rev = max(p.rev, row.Rev)
		return false
	}
	if row.Rev > p.rev && (row.Status == proto.StatusWorking || row.Status == proto.StatusDone || row.Status == proto.StatusIdle) {
		return true
	}
	if p.missingSince.IsZero() {
		p.missingSince = now
	}
	return false
}

// Expired also lets the regular sweep withdraw a card if no more lists arrive.
// The grace spans a complete screen read (10s) and the node's scan grace.
func (p *Presence) Expired(now time.Time) bool {
	return p != nil && !p.missingSince.IsZero() && now.Sub(p.missingSince) >= 15*time.Second
}

// Probes coalesces overlapping Codex list notifications. Keep one trailing
// look so an ownership change during the read is still observed.
type Probes struct {
	mu     sync.Mutex
	active map[[2]string]*probe
}

type probe struct {
	current, next *capture
}

type capture struct {
	row   proto.Session
	done  chan struct{}
	stale bool
}

// An upgrade may already be waiting on the queued read. A different pane or
// transcript must wake that waiter without granting permission to ring.
func (r *probe) invalidateChanged(row proto.Session) {
	if !SameCapture(r.current.row, row) {
		r.current.stale = true
	}
	if r.next != nil && !SameCapture(r.next.row, row) {
		r.next.stale = true
		close(r.next.done)
		r.next = nil
	}
}

// Observe invalidates even a first capture if a list gap or a new turn
// intervened. A later return of the same pane cannot validate the old read.
// Observe and Current run under the fleet lock alongside the pending map.
func (p *Probes) Observe(machine string, rows map[string]proto.Session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, r := range p.active {
		if key[0] != machine {
			continue
		}
		r.invalidateChanged(rows[key[1]])
	}
}

func (p *Probes) Current(machine, session string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.active[[2]string{machine, session}]
	return r == nil || !r.current.stale
}

// Refresh waits for this placeholder's probe. A superseded read cannot
// authorize a reminder, even if the same pane has already returned.
func (p *Probes) Refresh(ctx context.Context, machine string, sess proto.Session, read func(string, proto.Session)) bool {
	c := p.schedule(machine, sess, read)
	select {
	case <-c.done:
		return !c.stale && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// Schedule serializes Codex reads per terminal and remembers the newest request.
func (p *Probes) Schedule(machine string, sess proto.Session, read func(string, proto.Session)) {
	if sess.Agent != "codex" {
		go read(machine, sess)
		return
	}
	p.schedule(machine, sess, read)
}

func (p *Probes) schedule(machine string, sess proto.Session, read func(string, proto.Session)) *capture {
	key := [2]string{machine, sess.SessionID}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active == nil {
		p.active = make(map[[2]string]*probe)
	}
	if r := p.active[key]; r != nil {
		r.invalidateChanged(sess)
		if r.next == nil {
			r.next = &capture{done: make(chan struct{})}
		}
		r.next.row = sess
		return r.next
	}
	c := &capture{row: sess, done: make(chan struct{})}
	r := &probe{current: c}
	p.active[key] = r
	go func() {
		for {
			read(machine, r.current.row)
			p.mu.Lock()
			close(r.current.done)
			if r.next == nil {
				delete(p.active, key)
				p.mu.Unlock()
				return
			}
			r.current, r.next = r.next, nil
			p.mu.Unlock()
		}
	}()
	return c
}
