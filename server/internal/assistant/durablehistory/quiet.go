package durablehistory

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistant/histguard"
	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// Quiet conversations (#28304). A computer lists a quiet assistant conversation for a week, and at most 100 of them
// (server/internal/node/sessions_offline.go); Claude Code deletes a transcript left unchanged for cleanupPeriodDays, 30
// by default, when it starts. Copying listed conversations alone left one quiet for more than a week uncopied, and lost
// with its transcript. So the sweep also reads each computer's assistant history scan (sessions.history with
// assistant: true, every transcript in the assistant's own directories whatever its age) at most every quietScanEvery,
// and copies what it finds there that the computer lists no more: quiet the longest first (the nearest to their
// deletion), a few each sweep, through the listed conversations' own look and store. The host judges each an
// assistant's or not as it judges a listed one (Eligible), so a coding Agent's session never comes in, and the health
// space's stay out. A reader that opens such a conversation imports it too (Answer asks Eligible, which asks Quiet).

const (
	// quietScanEvery is how long a machine's history scan answers before it is read again, and how long after one
	// that failed (a node too old to answer it fails each time; the deadline it races is weeks away).
	quietScanEvery = time.Hour
	// quietScanTimeout bounds one scan, which pages through every assistant transcript on the machine.
	quietScanTimeout = 20 * time.Second
	// quietReadsPerSweep is how many quiet conversations one sweep stores from their source (each at most Sync's
	// eight pages); quietChecksPerSweep is how many it looks up in the database first.
	quietReadsPerSweep  = 4
	quietChecksPerSweep = 32
)

// quietBook is what the sweep knows of quiet conversations, under the book's lock.
type quietBook struct {
	// next is, by machine, when its history scan is due again.
	next map[string]time.Time
	// found is, by machine, what its last scan found that it did not list (no pane, not deleted, not a subagent, not
	// the health space's, an assistant's by the node's mark or its directory), by session id: what Quiet answers.
	found map[string]map[string]proto.Session
	// pending is, by machine, what of found the sweep has still to look at, quiet the longest first.
	pending map[string][]proto.Session
	// done is, by conversation as the scan found it, the revision at which nothing more of it can be copied: its copy
	// was found complete, or its source keeps no history generation, or it is deleted.
	done map[searchKey]int64
}

// quietBudget is what is left of one sweep's quiet work.
type quietBudget struct{ reads, checks int }

// Quiet is machine's conversation sid as the machine's last history scan found it, when the machine did not list it
// and it is not the health space's; false when no scan found it so.
func (c *Component) Quiet(machine, sid string) (proto.Session, bool) {
	aliases := c.host.PhysicalAliases(machine)
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	for _, alias := range aliases {
		if row, ok := c.history.quiet.found[alias][sid]; ok {
			return row, true
		}
	}
	return proto.Session{}, false
}

// sweepQuiet copies a few of the conversations machine's history scan found that it does not list (list: what it
// lists now), reading the scan again when it is due and nothing the last one found waits.
func (s *Component) sweepQuiet(ctx context.Context, st PageStore, machine, aliases string, list []proto.Session, budget *quietBudget) {
	if ctx.Value(histguard.LogicalHistoryOnlyKey{}) != nil {
		return // durable history is off: the sweep keeps only logical conversations' sources
	}
	listed := make(map[string]bool, len(list))
	for _, c := range list {
		listed[c.SessionID] = true
	}
	s.quietScan(ctx, machine, listed)
	for budget.reads > 0 && budget.checks > 0 && ctx.Err() == nil && !s.history.pressure.Holding(s.historyNow()) {
		c, ok := s.quietNext(machine)
		if !ok {
			return
		}
		k := searchKey{machine, c.SessionID}
		if listed[c.SessionID] || s.quietDone(k, c.Rev) {
			continue // listed again (the sweep's own look keeps it), or done at this revision
		}
		budget.checks--
		before, err := st.ConversationHistory(ctx, machine, c.SessionID)
		if err != nil {
			continue
		}
		if quietComplete(before, c.Rev) {
			s.quietMarkDone(k, c.Rev)
			continue
		}
		if !s.host.Eligible(ctx, machine, c.SessionID) {
			continue // deleted, shadowed, or not the assistant's
		}
		budget.reads--
		c.Assistant = true
		source, err := s.sweepConversation(ctx, st, machine, aliases, c)
		if errors.Is(err, ErrGenerationUnavailable) || IsConversationDeleted(err) {
			s.quietMarkDone(k, c.Rev) // nothing of it can be stored at this revision
			continue
		}
		if source == "" || err != nil {
			continue // read nothing, or failed: the next scan looks again
		}
		after, err := st.ConversationHistory(ctx, source, c.SessionID)
		switch {
		case err != nil:
		case quietComplete(after, c.Rev):
			s.quietMarkDone(k, c.Rev)
		case source == machine && coveredFromStart(after) > coveredFromStart(before):
			s.quietRequeue(machine, c) // a long one: its next pages at the end of the line
		}
	}
}

// quietScan reads machine's history scan when it is due and nothing the last one found waits. What it finds there
// that machine does not list (listed) waits for the sweep, quiet the longest first.
func (s *Component) quietScan(ctx context.Context, machine string, listed map[string]bool) {
	now := s.historyNow()
	q := &s.history.quiet
	s.history.mu.Lock()
	due := len(q.pending[machine]) == 0 && !now.Before(q.next[machine])
	if due {
		if q.next == nil {
			q.next = map[string]time.Time{}
		}
		q.next[machine] = now.Add(quietScanEvery)
	}
	s.history.mu.Unlock()
	if !due {
		return
	}
	scanCtx, cancel := context.WithTimeout(ctx, quietScanTimeout)
	rows, err := conversationhistory.FetchMachine(scanCtx, s.host.Call, machine, time.Time{}, time.Time{})
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			s.host.Logf("assistant: read the assistant history of %s for durable history: %v", machine, err)
		}
		return
	}
	found := map[string]proto.Session{}
	var pending []proto.Session
	for _, r := range rows {
		c := r.Session
		if c.SessionID == "" || listed[c.SessionID] || c.PaneID != "" || c.IsDeleted() || c.IsAssistantSubagent() ||
			c.Space == identity.SpaceHealth || identity.InHealthSpace(c.Cwd) {
			continue
		}
		if !c.Assistant && !identity.IsAssistantDir(c.Cwd) {
			continue // a node from before the assistant scan (#24570) answers with its Agents' sessions
		}
		c.MachineID, c.Title, c.LastText = machine, "", "" // kept for its identity, revision and directory only
		found[c.SessionID] = c
		pending = append(pending, c)
	}
	slices.SortStableFunc(pending, func(a, b proto.Session) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if q.found == nil {
		q.found, q.pending = map[string]map[string]proto.Session{}, map[string][]proto.Session{}
	}
	q.found[machine], q.pending[machine] = found, pending
}

// quietNext takes the next conversation machine's scan found that waits; false when none does.
func (c *Component) quietNext(machine string) (proto.Session, bool) {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	pending := c.history.quiet.pending[machine]
	if len(pending) == 0 {
		return proto.Session{}, false
	}
	c.history.quiet.pending[machine] = pending[1:]
	return pending[0], true
}

// quietRequeue puts machine's conversation row back at the end of what waits.
func (c *Component) quietRequeue(machine string, row proto.Session) {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	c.history.quiet.pending[machine] = append(c.history.quiet.pending[machine], row)
}

// quietDone says whether conversation k's copy was found complete at revision rev.
func (c *Component) quietDone(k searchKey, rev int64) bool {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	done, ok := c.history.quiet.done[k]
	return ok && done == rev
}

// quietMarkDone notes that conversation k's copy is complete at revision rev.
func (c *Component) quietMarkDone(k searchKey, rev int64) {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	if c.history.quiet.done == nil {
		c.history.quiet.done = map[searchKey]int64{}
	}
	c.history.quiet.done[k] = rev
}

// quietComplete says whether h holds its conversation whole, from the start to the source's end, at revision rev.
func quietComplete(h *db.ConversationHistory, rev int64) bool {
	return h != nil && h.Revision == rev && h.TailSeq != nil && logread.Covers(h.Coverage, 0, *h.TailSeq)
}

// coveredFromStart is how far h holds its conversation from the start (Sync's cursor); -1 when it holds none of it.
func coveredFromStart(h *db.ConversationHistory) int {
	if h != nil {
		for _, r := range h.Coverage {
			if r.From == 0 {
				return r.Through
			}
		}
	}
	return -1
}

// Booked are the conversations of the manager's origin book (conversationhistory.Book), read again at most every
// conversationhistory.BookRefresh; none without a store that keeps the book (conversationhistory.Keeper).
func (c *Component) Booked(ctx context.Context) []proto.Session {
	st, _ := c.host.Store().(conversationhistory.BookStore)
	return c.booked.Sessions(ctx, st, nil, func(ctx context.Context, machine, id string) (struct{}, bool, error) {
		return struct{}{}, c.host.ConversationAvailable(ctx, machine, id) != nil, nil
	})
}

// Stored are those of rows, booked conversations, that durable history holds a copy of, each with its UpdatedAt the
// copy's latest message when it has none; none while durable history is off (conversationhistory.Keeper). Reads of
// them then answer from the copy (Answer), their transcripts gone or not.
func (c *Component) Stored(ctx context.Context, rows []proto.Session) []proto.Session {
	st := c.DB(ctx)
	if st == nil {
		return nil
	}
	var out []proto.Session
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		h, err := st.ConversationHistory(ctx, row.MachineID, row.SessionID)
		if err != nil || h == nil || len(h.Coverage) == 0 {
			continue
		}
		if row.UpdatedAt.IsZero() {
			end := h.Coverage[len(h.Coverage)-1].Through
			if items, err := st.ConversationItems(ctx, h.MachineID, h.SessionID, h.History, 0, end, 1, true); err == nil && len(items) > 0 {
				row.UpdatedAt = items[len(items)-1].Item.TS
			}
		}
		out = append(out, row)
	}
	return out
}

var _ conversationhistory.Keeper = (*Component)(nil)
