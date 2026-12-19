package devices

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Cross-device session content search (#757 step 2, PR D; design: docs/plans/plan-session-search.md "3. Across
// computers: the manager fans out, the hub relays"): GET /api/v1/sessions/content-search asks every one of this
// manager's own computers sessions.search (devicewire.MethodSessionsSearch, server/internal/node
// sessions_search.go) and merges their already-redacted snippets into one answer, every computer getting a row in
// `computers` whether it answered or not. The hub relays the route to the manager the request names, else the
// default (devicewire.ContentSearchRoute, hub/devices_routes.go); fanning the same question out to more than one
// manager and merging across them (the plan's "Several managers") is PR D2's.
//
// Two deliberate simplifications of the plan doc, flagged for the maintainer rather than decided silently: (1) the
// request takes sessions.search's own structured params (query/project/harness/since/include_tools/limit/budget_ms,
// matching the node contract PR C actually shipped) instead of the plan's single `q` with `machine:`/`project:`/
// `harness:` operators and an `order=relevance|newest` choice; (2) results are merged newest-activity first rather
// than the plan's Reciprocal Rank Fusion score, since every computer's backend is "scan" (the same recency order)
// until a second backend (the plan's mnemo, not yet built) exists to fuse against.
//
// Modeled on usagewindows.go's refresh: concurrent asks with a per-computer deadline (contentSearchAskDeadline).
// None of its cache or single-flight: a content search answers the one question it was asked, not a bar every app
// polls the same way, so every call is fanned out fresh. The caller's own cancellation reaches every computer's own
// call: m.call ends in rpc.Peer.Call, which sends rpc.cancel for a method devices/conn.go's Peer.Cancels carries
// (devicewire.ReadCallMethods(), sessions.search among them, like model.http) once ctx ends — never
// context.WithoutCancel's "answer anyway, nobody is still waiting". That reaches the manager-to-node hop only: the
// hub's own peer connection to the manager (hub/bus.go's c.peer.Cancels) does not carry assistantwire.MethodHTTP, so
// a client that disconnects from the hub does not itself cut the manager's own wait short — a pre-existing property
// of every route the hub relays this way (usageRoutesRelayed included), not something this PR introduces or is
// positioned to fix; flagged for the maintainer rather than silently left unmentioned.
//
// Also flagged, not fixed here: a deleted Agent session's tombstone (internal/assistant/agentprefs fleet_deleted.go's
// hubDeleted, applied to sessions.list/archived) is not applied to a content search's results, since that
// bookkeeping lives in internal/assistant and this fan-out lives in internal/devices, which internal/assistant
// imports (so the reverse import would cycle). A deleted session can therefore still surface here until either this
// route moves to internal/assistant (which already filters by it) or the tombstone map grows a devices-visible
// accessor.

const (
	// contentSearchAskGrace is headroom over the computer's own budget_ms (sessions.search's, capped at
	// contentSearchMaxBudgetMS there) for the round trip and that node's own rpc.cancel grace, so a computer about
	// to answer on its own is not cut off by the manager's deadline a moment before it would have answered in full.
	contentSearchAskGrace = 3 * time.Second
	// contentSearchDefaultBudgetMS and contentSearchMaxBudgetMS mirror sessions.search's own bounds
	// (server/internal/node sessions_search.go searchDefaultBudget/searchMaxBudget) so the per-computer ask
	// deadline tracks what the node itself will spend. Kept as its own copy: the manager never imports
	// internal/node (docs/server/architecture.md "The hub is only a communication center" applies the same way to
	// the manager's own layering here).
	contentSearchDefaultBudgetMS = 2500
	contentSearchMaxBudgetMS     = 5000
	// contentSearchDefaultLimit and contentSearchMaxLimit mirror sessions.search's searchDefaultLimit/searchMaxLimit:
	// the merged answer is re-capped at the same bound once every computer's own (already capped) sessions are
	// combined and sorted, so the fan-out never shows more sessions than one computer would have on its own.
	contentSearchDefaultLimit = 20
	contentSearchMaxLimit     = 50
	// contentSearchCodeBusy is sessions.search's own refusal code when a newer call on the same computer superseded
	// this one (server/internal/node sessions_search.go codeSearchSuperseded): a copy of the literal, not an import
	// (the manager never imports internal/node), since the wire code is the contract, not the node's constant name.
	contentSearchCodeBusy = "superseded"
)

// contentSearchSource is one of this manager's own computers, asked in parallel.
type contentSearchSource struct {
	id, name string
	online   bool
	ask      func(ctx context.Context) (devicewire.SessionsSearchReply, error)
}

// contentSearchSources is every computer this manager connects, bound to params (every one is asked the same
// question): online decides whether it is actually asked (contentSearchFanOut).
func (d *Devices) contentSearchSources(params devicewire.SessionsSearchParams) []contentSearchSource {
	var out []contentSearchSource
	for _, m := range d.machinesNow() {
		m.mu.Lock()
		online := m.online
		m.mu.Unlock()
		out = append(out, contentSearchSource{id: m.cfg.ID, name: m.name(), online: online, ask: func(ctx context.Context) (devicewire.SessionsSearchReply, error) {
			var reply devicewire.SessionsSearchReply
			err := m.call(ctx, devicewire.MethodSessionsSearch, params, &reply)
			return reply, err
		}})
	}
	return out
}

// contentSearchClampBudgetMS clamps n (an HTTP caller's raw budget_ms, which strconv.Atoi can hand back as large as
// an int holds) into sessions.search's own bounds *before* any arithmetic turns it into a time.Duration, so a huge
// value can never overflow that conversion and silently wrap into a negative or tiny duration. The clamped value is
// what both the per-computer ask deadline and the node's own call use (contentSearchRoutes stores it back into
// params.BudgetMS), so a computer is never asked for a budget its own clamp would have replaced with something
// smaller anyway.
func contentSearchClampBudgetMS(n int) int {
	switch {
	case n <= 0:
		return contentSearchDefaultBudgetMS
	case n > contentSearchMaxBudgetMS:
		return contentSearchMaxBudgetMS
	default:
		return n
	}
}

// contentSearchAskDeadline is how long one computer is given to answer: its own (already-clamped) budget_ms plus
// contentSearchAskGrace. Deriving the manager's per-computer ctx from the caller's (context.WithTimeout, never
// WithoutCancel) still honors a shorter deadline or an earlier cancellation of the caller's own.
func contentSearchAskDeadline(budgetMS int) time.Duration {
	return time.Duration(contentSearchClampBudgetMS(budgetMS))*time.Millisecond + contentSearchAskGrace
}

func contentSearchLimit(n int) int {
	switch {
	case n <= 0:
		return contentSearchDefaultLimit
	case n > contentSearchMaxLimit:
		return contentSearchMaxLimit
	default:
		return n
	}
}

// contentSearchResult is one devicewire.SearchSession tagged with the computer it came from: session.items (and
// every other per-session route) is a {mid}/{sid} route, so the merged answer must say which computer's {mid} to
// use.
type contentSearchResult struct {
	devicewire.SearchSession
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name,omitempty"`
}

// contentSearchComputer is one computer's own row in the answer (plan doc section 3), present whether it answered
// or not, so the apps can draw a coverage line ("Searched 2 of 3 computers · computer-c is offline"). Status is
// "searched" (a complete answer), "partial" (its own budget ran out), "offline" (not connected: no call was made),
// "timeout" (it did not answer before contentSearchAskDeadline), "outdated" (it does not know sessions.search yet),
// "busy" (superseded by another search on it meanwhile) or "error" (Code is the node's rpc.Error code, if any).
// NotCovered carries that computer's own Uncovered (by program) when it answered.
type contentSearchComputer struct {
	MachineID      string         `json:"machine_id"`
	MachineName    string         `json:"name,omitempty"`
	Status         string         `json:"status"`
	Code           string         `json:"code,omitempty"`
	Backend        string         `json:"backend,omitempty"`
	TookMS         int64          `json:"took_ms,omitempty"`
	SearchedBackTo time.Time      `json:"searched_back_to,omitzero"`
	NotCovered     map[string]int `json:"not_covered,omitempty"`
}

// contentSearchReply is GET /api/v1/sessions/content-search's body. Partial is true when any computer's row is not
// "searched" (its own answer was partial, or it did not fully answer at all): the merged Results are only as
// complete as Computers says. More is true when any computer said so itself, or when the merge had more sessions
// than Results kept.
type contentSearchReply struct {
	Results   []contentSearchResult   `json:"results"`
	Computers []contentSearchComputer `json:"computers"`
	Partial   bool                    `json:"partial,omitempty"`
	More      bool                    `json:"more,omitempty"`
}

// contentSearchAsked is one source's outcome: its reply (zero value when err != nil or it was never asked), the
// error (nil for "offline": it was never asked at all), how long the ask took, and whether its own ctx (not the
// caller's) ran out first.
type contentSearchAsked struct {
	reply   devicewire.SessionsSearchReply
	err     error
	took    time.Duration
	timeout bool
}

// contentSearchFanOut asks every online source in parallel, each bounded by contentSearchAskDeadline derived from
// ctx (the caller's own cancellation and deadline both reach it), and merges the answers.
func (d *Devices) contentSearchFanOut(ctx context.Context, params devicewire.SessionsSearchParams) contentSearchReply {
	sources := d.contentSearchSources(params)
	ask := contentSearchAskDeadline(params.BudgetMS)
	asked := make([]contentSearchAsked, len(sources))
	var wg sync.WaitGroup
	for i, s := range sources {
		if !s.online {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			c, cancel := context.WithTimeout(ctx, ask)
			defer cancel()
			reply, err := s.ask(c)
			asked[i] = contentSearchAsked{reply: reply, err: err, took: time.Since(start), timeout: err != nil && c.Err() == context.DeadlineExceeded}
		}()
	}
	wg.Wait()
	return mergeContentSearch(sources, asked, contentSearchLimit(params.Limit))
}

// contentSearchStatus classifies one source's outcome as the plan doc's per-computer status.
func contentSearchStatus(s contentSearchSource, a contentSearchAsked) (status, code string) {
	if !s.online {
		return "offline", ""
	}
	if a.err == nil {
		// Uncovered (e.g. a Codex App chat whose history refresh failed) is also an incomplete answer, even on a
		// node build that does not itself set Partial for it (server/internal/node sessions_search_scan.go): the
		// apps' coverage line must not read "searched" when sessions were silently skipped.
		if a.reply.Partial || len(a.reply.Uncovered) > 0 {
			return "partial", ""
		}
		return "searched", ""
	}
	if a.timeout {
		return "timeout", ""
	}
	if unknownMethod(a.err) {
		return "outdated", ""
	}
	var re *rpc.Error
	if errors.As(a.err, &re) {
		if re.Code == contentSearchCodeBusy {
			return "busy", re.Code
		}
		return "error", re.Code
	}
	return "error", ""
}

// mergeContentSearch combines every source's outcome (sources[i] paired with asked[i]) into one reply, results
// newest-activity first (mergeContentSearch's own doc comment above explains why not RRF yet), capped at limit.
func mergeContentSearch(sources []contentSearchSource, asked []contentSearchAsked, limit int) contentSearchReply {
	var out contentSearchReply
	var all []contentSearchResult
	for i, s := range sources {
		a := asked[i]
		status, code := contentSearchStatus(s, a)
		computer := contentSearchComputer{MachineID: s.id, MachineName: s.name, Status: status, Code: code}
		if status != "searched" {
			out.Partial = true
		}
		if s.online {
			computer.TookMS = a.took.Milliseconds()
		}
		if a.err == nil && s.online {
			r := a.reply
			computer.Backend = r.Backend
			computer.SearchedBackTo = r.SearchedBackTo
			if len(r.Uncovered) > 0 {
				computer.NotCovered = r.Uncovered
			}
			if r.More {
				out.More = true
			}
			for _, sess := range r.Sessions {
				all = append(all, contentSearchResult{SearchSession: sess, MachineID: s.id, MachineName: s.name})
			}
		}
		out.Computers = append(out.Computers, computer)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].UpdatedAt.After(all[j].UpdatedAt) })
	if len(all) > limit {
		all = all[:limit]
		out.More = true
	}
	out.Results = all
	if out.Results == nil {
		out.Results = []contentSearchResult{}
	}
	if out.Computers == nil {
		out.Computers = []contentSearchComputer{}
	}
	return out
}

// contentSearchRoutes is GET /api/v1/sessions/content-search (devicewire.ContentSearchRoute). query is required
// (non-empty here; its own further bounds, like the 200-rune cap, are sessions.search's to enforce per computer, so
// a node from a later PR tightening them needs no change here); project, harness, since, include_tools and limit
// pass through to every computer's own sessions.search as they are, and budget_ms is clamped
// (contentSearchClampBudgetMS) before it is stored, so every computer is asked for exactly the budget the manager's
// own per-computer deadline (contentSearchAskDeadline) is enforcing.
func (d *Devices) contentSearchRoutes(mux *http.ServeMux) {
	mux.HandleFunc(devicewire.ContentSearchRoute, func(w http.ResponseWriter, r *http.Request) {
		// url.ParseQuery, not r.URL.Query() (which discards its own error): a malformed escape in one parameter
		// must 400, not silently drop that parameter and widen the search to everything.
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeErr(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		query := strings.TrimSpace(q.Get("query"))
		if query == "" {
			writeErr(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		params := devicewire.SessionsSearchParams{
			Query:        query,
			Project:      q.Get("project"),
			Harness:      q.Get("harness"),
			IncludeTools: q.Get("include_tools") == "1" || q.Get("include_tools") == "true",
		}
		if v := q.Get("since"); v != "" {
			since, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeErr(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
				return
			}
			params.Since = since
		}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				writeErr(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
				return
			}
			params.Limit = n
		}
		if v := q.Get("budget_ms"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				writeErr(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
				return
			}
			// Clamped here, not just inside contentSearchAskDeadline: the same bounded value must reach every
			// computer's own sessions.search call, so the manager never asks for a budget bigger than the deadline
			// it is itself enforcing.
			params.BudgetMS = contentSearchClampBudgetMS(n)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, d.contentSearchFanOut(r.Context(), params))
	})
}
