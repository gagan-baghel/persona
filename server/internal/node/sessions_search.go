package node

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/chatsearch/searchtext"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// sessions.search's own bounds (docs/plans/plan-session-search.md "Limits" and "Answer"). searchDefaultLimit and
// searchMaxLimit bound how many sessions a scan returns; searchDefaultBudget and searchMaxBudget bound how long
// one scan runs before it answers partial; searchMaxHitsPerSession and searchResultCap bound the answer's size.
const (
	searchDefaultLimit      = 20
	searchMaxLimit          = 50
	searchDefaultBudget     = 2500 * time.Millisecond
	searchMaxBudget         = 5000 * time.Millisecond
	searchMaxHitsPerSession = 3
	searchResultCap         = 64 << 10 // 64 KiB of snippet text, across every session
	searchMaxQueryRunes     = 200
)

// codeSearchSuperseded is sessions.search's refusal when a newer search on the same node cancelled this one: one
// scan runs at a time per node (docs/plans/plan-session-search.md "When the scan stops").
const codeSearchSuperseded = "superseded"

func init() {
	nodeRPC(devicewire.MethodSessionsSearch, (*Node).sessionsSearch)
}

// searchSlot is one in-flight sessions.search call's cancellation. A new call stores its own slot in
// Node.searchActive and, finding an old one there, marks it superseded and cancels its context; the old call's
// own handler sees ctx end, notices superseded and answers codeSearchSuperseded instead of a part-built result.
type searchSlot struct {
	cancel     context.CancelFunc
	superseded atomic.Bool
}

// sessionsSearch answers sessions.search: a bounded local scan of this node's own Agent sessions
// (sessions_search_scan.go), never a transcript, a path or the query itself in anything it logs. Only one scan
// runs per node at a time; a new call supersedes whatever sessions.search call is still running.
func (n *Node) sessionsSearch(ctx context.Context, p devicewire.SessionsSearchParams) (devicewire.SessionsSearchReply, error) {
	var none devicewire.SessionsSearchReply
	query := strings.TrimSpace(p.Query)
	if query == "" {
		return none, errors.New("sessions.search: query is required")
	}
	if len([]rune(query)) > searchMaxQueryRunes {
		return none, errors.New("sessions.search: query is too long")
	}
	switch p.Harness {
	case "", "claude", "codex", "codex_app":
	default:
		return none, errors.New("sessions.search: unknown harness")
	}
	words := searchtext.Words(query)
	if len(words) == 0 {
		return none, errors.New("sessions.search: query has no searchable words")
	}
	limit := p.Limit
	if limit <= 0 {
		limit = searchDefaultLimit
	} else if limit > searchMaxLimit {
		limit = searchMaxLimit
	}
	budget := time.Duration(p.BudgetMS) * time.Millisecond
	if budget <= 0 {
		budget = searchDefaultBudget
	} else if budget > searchMaxBudget {
		budget = searchMaxBudget
	}

	parent := ctx // distinct from the budget's own deadline below: parent.Err() is the caller's own cancellation/deadline, never ours
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	slot := &searchSlot{cancel: cancel}
	n.searchMu.Lock()
	prev := n.searchActive
	n.searchActive = slot
	n.searchMu.Unlock()
	if prev != nil {
		prev.superseded.Store(true)
		prev.cancel()
	}
	defer func() {
		n.searchMu.Lock()
		if n.searchActive == slot {
			n.searchActive = nil
		}
		n.searchMu.Unlock()
	}()

	reply := n.sessionsSearchScan(ctx, words, p, limit)
	if slot.superseded.Load() {
		return none, &rpc.Error{Code: codeSearchSuperseded, Message: "sessions.search: superseded by a newer search on this node"}
	}
	if err := parent.Err(); err != nil {
		// The caller's own context ended — cancelled (rpc.cancel) or its own deadline, shorter than our budget —
		// never our own budget timeout (ctx's, derived from parent): that one still answers a normal partial reply.
		return none, err
	}
	return reply, nil
}
