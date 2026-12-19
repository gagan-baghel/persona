package larksync

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// Message search bounds. POST /open-apis/search/v2/message gives at most 100 distinct messages of one time window,
// whatever the window holds: past them it answers has_more=false, repeats hits, or refuses the next page
// (codeSearchRefused). So the last page never proves that a window was read; only an answer below the limit does
// (#28799).
const (
	searchHitsLimit  = 100            // distinct hits from which a window's answer may be cut off
	searchPageSize   = 50             // the platform's most per page
	searchPagesLimit = 4              // pages asked of one window: repeated hits can keep an answer below the limit
	searchWindowMost = 24 * time.Hour // the widest window asked for, so a stopped run repeats at most this much
	searchGapsMost   = 50             // unread spans a cursor keeps; beyond them the oldest two become one
	searchDenseMost  = 50             // cut-off seconds a cursor lists, newest first; DenseSeen counts them all

	// codeSearchRefused is "invalid param", which the platform also answers to a page past a window's limit.
	codeSearchRefused = 1278001
)

// searchProgress is a message search cursor. Everything up to To was searched except Gaps; a cursor with neither Gaps
// nor Dense is written as To alone in decimal seconds, the form every earlier build reads and writes. An earlier build
// reads the JSON form as no cursor and starts over, which costs requests and loses nothing.
type searchProgress struct {
	To        int64      `json:"to"`
	Gaps      [][2]int64 `json:"gaps,omitempty"`       // spans still to search, [from, to] in seconds, oldest first
	Width     int64      `json:"width,omitempty"`      // how many seconds the next window covers; 0: the widest
	Dense     []int64    `json:"dense,omitempty"`      // seconds that hold more messages than one window gives
	DenseSeen int        `json:"dense_seen,omitempty"` // how many such seconds were met in all
}

func parseSearchProgress(raw string) searchProgress {
	var p searchProgress
	if raw = strings.TrimSpace(raw); strings.HasPrefix(raw, "{") {
		if json.Unmarshal([]byte(raw), &p) != nil {
			return searchProgress{}
		}
		return p
	}
	p.To = parseUnix(raw)
	return p
}

func (p searchProgress) encode() string {
	if len(p.Gaps) == 0 && len(p.Dense) == 0 {
		return unixCursor(p.To)
	}
	raw, _ := json.Marshal(p)
	return string(raw)
}

// extend adds the span since the last run (less the overlap, for messages indexed late) up to end; a search that never
// ran starts at backfillFrom.
func (p *searchProgress) extend(backfillFrom, end int64) {
	from := backfillFrom
	if p.To > 0 {
		from = p.To - int64(messageOverlap/time.Second)
	}
	if from >= end {
		return // the clock went back: nothing new to search
	}
	p.To = max(p.To, end)
	p.Gaps = append(p.Gaps, [2]int64{from, end})
	slices.SortFunc(p.Gaps, func(a, b [2]int64) int { return int(a[0] - b[0]) })
	merged := p.Gaps[:1]
	for _, g := range p.Gaps[1:] {
		if last := &merged[len(merged)-1]; g[0] <= last[1] {
			last[1] = max(last[1], g[1])
		} else {
			merged = append(merged, g)
		}
	}
	for len(merged) > searchGapsMost {
		merged[1][0] = merged[0][0]
		merged = merged[1:]
	}
	p.Gaps = merged
}

// window is the next span to ask for: the newest part of the newest gap, so a chat started today is found before the
// backfill is through.
func (p *searchProgress) window() (from, to int64) {
	most := int64(searchWindowMost/time.Second) + 1 // both ends count
	if p.Width <= 0 || p.Width > most {
		p.Width = most
	}
	g := p.Gaps[len(p.Gaps)-1]
	return max(g[0], g[1]-p.Width+1), g[1]
}

// split makes the next window half of [from, to], down to a single second.
func (p *searchProgress) split(from, to int64) { p.Width = (to - from + 2) / 2 }

// searched takes [from, to], the window() answered, out of the newest gap. The next window shares its first second:
// the platform counts both ends in, and a hit read twice is one message.
func (p *searchProgress) searched(from, to int64) {
	last := len(p.Gaps) - 1
	switch {
	case from <= p.Gaps[last][0]:
		p.Gaps = p.Gaps[:last]
	case from == to:
		p.Gaps[last][1] = to - 1
	default:
		p.Gaps[last][1] = from
	}
}

// addDense records that second holds more messages than the platform gives; false when that is known already.
func (p *searchProgress) addDense(second int64) bool {
	if slices.Contains(p.Dense, second) {
		return false
	}
	p.DenseSeen++
	p.Dense = append(p.Dense, second)
	slices.SortFunc(p.Dense, func(a, b int64) int { return int(b - a) })
	p.Dense = p.Dense[:min(len(p.Dense), searchDenseMost)]
	return true
}

// messageSearch is one use of message search.
type messageSearch struct {
	resource string // its cursor key
	// errResource names its failures. It is never resource: an error under a cursor's own key drops that cursor
	// (movedCursors), and the windows searched before the failure count.
	errResource string
	op          string
	chatType    string // "" for every chat
	// take reads one window's hits. False: the budget ran out before all of them were read, so the window is asked
	// for again.
	take func(ctx context.Context, ids []string) (bool, error)
}

// searchMessages walks ms's unread time windows from the newest to the oldest and saves how far it got after a stop or
// a failure, so the next run goes on there. A window that reaches the platform's limit is split in halves down to a
// single second; a second that still reaches it is read as far as the platform goes, kept in the cursor (Dense) and
// reported once, never asked for again as unread. done: nothing is left to search.
func (r *run) searchMessages(ctx context.Context, ms messageSearch) (done bool, err error) {
	prog := parseSearchProgress(r.cursors[ms.resource])
	prog.extend(r.backfillFrom().Unix(), r.start.Unix())
	moved := false
	stop := func(err error) (bool, error) {
		if moved { // otherwise the saved cursor says the same already
			r.moveCursor(ms.resource, prog.encode())
		}
		if err == nil {
			r.partial = true
			return false, nil
		}
		return false, r.settle(ctx, ms.errResource, err)
	}
	for len(prog.Gaps) > 0 {
		if r.overBudget() {
			return stop(nil)
		}
		from, to := prog.window()
		ids, whole, err := r.searchWindow(ctx, ms, from, to)
		if err != nil {
			return stop(err)
		}
		if !whole && from < to {
			prog.split(from, to)
			moved = true
			continue
		}
		ok, err := ms.take(ctx, ids)
		if err != nil {
			return stop(err)
		}
		if !ok {
			// Too much for what was left of the budget: a smaller window next time, so a busy one cannot use up every
			// run without ever being finished.
			prog.split(from, to)
			moved = true
			return stop(nil)
		}
		if !whole && prog.addDense(to) {
			r.errs = append(r.errs, larksyncwire.ResourceError{
				Resource: ms.resource + ":dense", Kind: larksyncwire.ErrKindUnreadable,
				Detail: fmt.Sprintf("%s: the second at %s holds %d messages or more, the most the platform gives; the rest of it was not searched",
					ms.op, time.Unix(to, 0).UTC().Format(time.RFC3339), searchHitsLimit),
			})
		}
		prog.searched(from, to)
		moved = true
		if len(ids) < searchHitsLimit/4 {
			prog.Width *= 2 // window() keeps it under the widest
		}
	}
	prog.Width = 0
	r.moveCursor(ms.resource, prog.encode())
	r.complete(ms.errResource)
	return true, nil
}

// searchWindow is the distinct hits of [from, to] (seconds, both counted in). whole is false when the platform may hold
// more than it gave.
func (r *run) searchWindow(ctx context.Context, ms messageSearch, from, to int64) (ids []string, whole bool, err error) {
	body := map[string]string{"query": "", "start_time": strconv.FormatInt(from, 10), "end_time": strconv.FormatInt(to, 10)}
	if ms.chatType != "" {
		body["chat_type"] = ms.chatType
	}
	seen := map[string]bool{}
	tok := ""
	for range searchPagesLimit {
		var data struct {
			page
			Items []string `json:"items"`
		}
		q := map[string]string{"page_size": strconv.Itoa(searchPageSize), "user_id_type": "open_id"}
		if tok != "" {
			q["page_token"] = tok
		}
		err := r.sess.getJSON(ctx, request{family: famSearch, op: ms.op, method: "POST", path: "/open-apis/search/v2/message", query: q, body: body}, &data)
		if err != nil {
			if e := asSyncError(err); tok != "" && e != nil && e.Code == codeSearchRefused {
				return ids, false, nil
			}
			return nil, false, err
		}
		for _, id := range data.Items {
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) >= searchHitsLimit {
			return ids, false, nil
		}
		if !data.HasMore || data.PageToken == "" {
			return ids, true, nil
		}
		tok = data.PageToken
	}
	return ids, false, nil
}

// unreadHits are the hits this run has to fetch: those it has not read, and that this binding did not store before
// through one of entries.
func (r *run) unreadHits(ctx context.Context, ids []string, entries ...string) ([]string, error) {
	var keys []string
	for _, id := range ids {
		if key := larksyncwire.KeyMessage + id; r.msgs[key] == nil {
			keys = append(keys, key)
		}
	}
	if err := r.lookup(ctx, keys...); err != nil {
		return nil, err
	}
	var out []string
	for _, key := range keys {
		known := r.known[key]
		if known.ok && slices.ContainsFunc(known.rec.Sources, func(s larksyncwire.SourceRef) bool {
			return s.Channel == larksyncwire.ConnectorID && s.Binding == r.b.Key && slices.Contains(entries, s.Entry)
		}) {
			continue
		}
		out = append(out, strings.TrimPrefix(key, larksyncwire.KeyMessage))
	}
	return out, nil
}

// readP2PDiscovery runs only the p2p chat discovery step (used by ModeIM incremental syncs to pick up newly started
// single chats without running the broader unfiltered message search).
func (r *run) readP2PDiscovery(ctx context.Context) error {
	_, err := r.discoverP2PChats(ctx)
	return err
}

// readSearch first discovers single (p2p) chats via chat_type=p2p_chat search and backfills each discovered chat's
// full history through GET /open-apis/im/v1/messages (so active group chats cannot crowd p2p chats out of the search
// results), then runs the general message search for anything else the chat list does not reach (such as a chat the
// owner left). Best effort: a failure keeps the windows searched before it and fails nothing but the search.
func (r *run) readSearch(ctx context.Context) error {
	if r.b.Tier != larksyncwire.TierFull || r.overBudget() {
		return nil
	}
	ok, err := r.discoverP2PChats(ctx)
	if err != nil || !ok {
		return err
	}
	firstPass := parseUnix(r.cursors[searchResource]) == 0 // not read to its end yet: links in old messages count as backfill
	_, err = r.searchMessages(ctx, messageSearch{
		resource: searchResource, errResource: generalSearchErrors, op: "search messages",
		take: func(ctx context.Context, ids []string) (bool, error) { return r.takeSearchHits(ctx, ids, firstPass) },
	})
	return err
}

// takeSearchHits reads one window's hits of the general search. Nothing of a window that fails or runs out of budget
// is kept: it is asked for again.
func (r *run) takeSearchHits(ctx context.Context, ids []string, firstPass bool) (bool, error) {
	unread, err := r.unreadHits(ctx, ids, larksyncwire.EntryChat, larksyncwire.EntrySearch)
	if err != nil {
		return false, err
	}
	var found []larksyncwire.Message
	extraURLs := map[string][]string{}
	for _, id := range unread {
		if r.overBudget() {
			return false, nil
		}
		m, urls, ok, err := r.fetchMessageWithURLs(ctx, id)
		if err != nil {
			return false, err
		}
		if ok {
			found = append(found, m)
			if len(urls) > 0 {
				extraURLs[m.ID] = urls
			}
		}
	}
	for _, id := range ids { // hits already read through a chat: only the search source is added
		if st := r.msgs[larksyncwire.KeyMessage+id]; st != nil {
			r.addMessage(searchResource, st.msg, larksyncwire.EntrySearch)
		}
	}
	r.nameSenders(ctx, found)
	for _, m := range found {
		r.addMessage(searchResource, m, larksyncwire.EntrySearch)
		backfill := firstPass && !m.At.IsZero() && r.start.Sub(m.At) > recentLinkWindow
		r.findMessageLeads(searchResource, larksyncwire.EntryMessage, m.Text, m.At, backfill)
		for _, u := range extraURLs[m.ID] {
			r.findMessageLeads(searchResource, larksyncwire.EntryMessage, u, m.At, backfill)
		}
	}
	return true, nil
}

// discoverP2PChats searches messages filtered to chat_type="p2p_chat" to find single chats that
// GET /open-apis/im/v1/chats omits for user tokens. Each newly discovered chat is immediately backfilled via readChat
// (im/v1/messages) and remembered in p2pChatsResource so subsequent hits from the same chat skip fetchRawMessage and
// future runs sync it incrementally without relying on search.
// ok is true when discovery finished normally and general readSearch may proceed.
func (r *run) discoverP2PChats(ctx context.Context) (bool, error) {
	if r.b.Tier != larksyncwire.TierFull || r.overBudget() {
		return false, nil
	}
	r.loadP2PChats()
	defer r.saveP2PChats()
	return r.searchMessages(ctx, messageSearch{
		resource: p2pSearchResource, errResource: searchResource, op: "search p2p messages", chatType: searchChatTypeP2P,
		take: r.takeP2PHits,
	})
}

// takeP2PHits finds the chats of one window's hits and reads those this run has not read.
func (r *run) takeP2PHits(ctx context.Context, ids []string) (bool, error) {
	unread, err := r.unreadHits(ctx, ids, larksyncwire.EntryChat) // stored through its chat: that chat is known
	if err != nil {
		return false, err
	}
	for _, id := range unread {
		if r.p2pHits[id] || r.msgs[larksyncwire.KeyMessage+id] != nil {
			continue // looked at in another window, or read through readChat since
		}
		if r.overBudget() {
			return false, nil
		}
		am, ok, err := r.fetchRawMessage(ctx, id)
		if err != nil {
			return false, err
		}
		if !ok || am.ChatID == "" {
			r.p2pHits[id] = true
			continue
		}
		if existing, known := r.chats[am.ChatID]; known && existing.kind != "" && existing.kind != "p2p" {
			r.p2pHits[id] = true
			continue // never reclassify a group/topic chat returned by listChats
		}
		r.recordP2PChat(am.ChatID, r.p2pChats[am.ChatID])
		if !r.readChats[am.ChatID] {
			if r.overBudget() {
				return false, nil
			}
			ci := chatInfo{id: am.ChatID, name: r.p2pChats[am.ChatID], kind: "p2p"}
			r.chats[am.ChatID] = ci
			if err := r.readChat(ctx, ci); err != nil {
				return false, err
			}
		}
		r.p2pHits[id] = true
	}
	return true, nil
}
