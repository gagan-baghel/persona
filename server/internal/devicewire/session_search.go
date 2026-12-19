package devicewire

import (
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// SearchItemID names one item within a session, as session.items' own `item_id` does: a named type (rather than a
// bare string) so a client's generated contract keeps an item id apart from a session id, a tool-use id or any
// other string (server/internal/CLAUDE.md "contract-bare-id"). Empty for a hit in an older Codex segment
// (SearchHit.Segment "older"), which session.items cannot open directly.
type SearchItemID string

// MethodSessionsSearch asks a node to search its own Agent sessions' content (#757 step 2). The name is plural,
// like sessions.list and sessions.exists, never "session.search": the node's method table
// (server/internal/node/node_methods.go tableRefusal) treats any "session."-prefixed name as a session-bound
// method and panics at registration if one is added through nodeRPC, which answers methods outside that binding.
const MethodSessionsSearch = "sessions.search"

// SessionsSearchMethod asks the node to search the Agent sessions it reads locally and return redacted snippets.
// Requires node capability nodeproto.SessionsSearch. Older nodes answer unknown method.
var SessionsSearchMethod = buswire.Method[SessionsSearchParams, SessionsSearchReply]{Name: MethodSessionsSearch}

// SessionsSearchParams is one content search of this node's own Agent sessions. Query is required and at most 200
// runes (searchtext.Words' own limit); Project and Harness narrow the search to sessions under one working
// directory or one kind of Agent ("claude", "codex" or "codex_app"); Since narrows it to sessions whose newest
// activity is no older than that time (a zero Since, left out, narrows nothing). IncludeTools additionally indexes tool names and redacted tool input/output
// (never raw, see proto.RedactArgs); without it only the user's and the assistant's words are searched
// (searchtext.IndexText). Limit bounds how many sessions are returned (default 20, maximum 50) and BudgetMS bounds
// how long the node spends scanning before it answers partial (default 2500, maximum 5000).
type SessionsSearchParams struct {
	Query        string    `json:"query"`
	Project      string    `json:"project,omitempty"`
	Harness      string    `json:"harness,omitempty"`
	Since        time.Time `json:"since,omitzero"`
	IncludeTools bool      `json:"include_tools,omitempty"`
	Limit        int       `json:"limit,omitempty"`
	BudgetMS     int       `json:"budget_ms,omitempty"`
}

// SessionsSearchReply is what the node found, bounded to 3 hits per session and 64 KiB in all (sessions_search.go
// searchResultCap). Backend is always "scan" for now (a mnemo backend is a later PR). Partial is true when the
// node's budget ran out before every candidate was searched; SearchedBackTo is then the modification time of the
// oldest session it finished searching, so the caller knows how far back the answer reaches (left out while zero). More is true when the
// node stopped at Limit sessions with hits rather than running out of candidates or budget. Uncovered counts, by
// program ("codex_app" for Codex App chats the budget did not reach; other program names for sessions this node
// reads only through another program's own API, not covered by this PR), sessions this search could not search at
// all.
type SessionsSearchReply struct {
	Backend        string          `json:"backend"`
	Partial        bool            `json:"partial,omitempty"`
	More           bool            `json:"more,omitempty"`
	SearchedBackTo time.Time       `json:"searched_back_to,omitzero"`
	Uncovered      map[string]int  `json:"uncovered,omitempty"`
	Sessions       []SearchSession `json:"sessions,omitempty"`
}

// SearchSession is one Agent session with at least one hit. Harness is "claude", "codex" or "codex_app". Partial is
// true when the session has more matching items than MoreHits plus the returned Hits account for, or when the
// session's older Codex segments (segment "older") were not all searched before the budget ran out.
type SearchSession struct {
	SessionID wireids.SessionID `json:"session_id"`
	Harness   string            `json:"harness"`
	Cwd       string            `json:"cwd,omitempty"`
	Title     string            `json:"title,omitempty"`
	StartedAt time.Time         `json:"started_at,omitzero"`
	UpdatedAt time.Time         `json:"updated_at,omitzero"`
	Partial   bool              `json:"partial,omitempty"`
	Hits      []SearchHit       `json:"hits"`
	MoreHits  int               `json:"more_hits,omitempty"`
}

// SearchHitRole is who a hit's item came from: the item's own role ("user", "assistant", …), or SearchHitTool for a
// tool call or its output. A role this side does not know is read as it came.
type SearchHitRole string

// SearchHitTool is the role of a hit on a tool call or its output.
const SearchHitTool SearchHitRole = "tool"

// SearchHit is one matching item, or one matching older Codex segment of a continued thread. ItemID and Seq are
// what session.items uses to land on the item; both are empty/0 for Segment "older" (a hit in a continued Codex
// thread's earlier rollout file, which session.items cannot open directly: it opens a thread at its newest file,
// docs/plans/plan-session-search.md "A continued Codex thread is one session"). Segment is otherwise "" for an
// ordinary visible item. Snippet and Ranges come from searchtext.Snippet, already redacted
// (transcript.SanitizeShareText) and clipped; Ranges are UTF-16 offsets into Snippet, as the apps count them.
type SearchHit struct {
	ItemID  SearchItemID  `json:"item_id,omitempty"`
	Seq     int           `json:"seq,omitempty"`
	Segment string        `json:"segment,omitempty"`
	Role    SearchHitRole `json:"role"`
	TS      time.Time     `json:"ts,omitzero"`
	Snippet string        `json:"snippet"`
	Ranges  [][2]int      `json:"ranges,omitempty"`
}
