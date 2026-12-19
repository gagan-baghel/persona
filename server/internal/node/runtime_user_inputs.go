package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/node/runtimeextras"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type runtimeUserInputsFlightKey struct {
	conn       *runtimeConn
	sessionID  string
	beforeSeq  int
	metaOnly   bool
	highlights bool
	pendingKey string
	starredKey string
}

type runtimeUserInputsFlight struct {
	done     chan struct{}
	cancel   context.CancelFunc
	waiters  int
	finished bool
	res      proto.UserInputIndex
	err      error
}

// runtimeUserInputsFlightGroup coalesces concurrent identical runtime user_inputs scans without
// caching completed responses across revisions. Each waiter waits with its own context; the
// underlying scan is cancelled only when every waiter has cancelled.
type runtimeUserInputsFlightGroup struct {
	mu      sync.Mutex
	flights map[runtimeUserInputsFlightKey]*runtimeUserInputsFlight
}

func canonicalIDSetKey(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	norm := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			norm = append(norm, id)
		}
	}
	if len(norm) == 0 {
		return ""
	}
	sort.Strings(norm)
	norm = slices.Compact(norm)
	raw, err := json.Marshal(norm)
	if err != nil {
		return strings.Join(norm, "\x00")
	}
	return string(raw)
}

func cloneUserInputIndex(in proto.UserInputIndex) proto.UserInputIndex {
	out := in
	if in.ClearFloorSeq != nil {
		v := *in.ClearFloorSeq
		out.ClearFloorSeq = &v
	}
	if in.Inputs != nil {
		out.Inputs = make([]proto.UserInputPosition, len(in.Inputs))
		for i, pos := range in.Inputs {
			if pos.Marks != nil {
				pos.Marks = slices.Clone(pos.Marks)
			}
			out.Inputs[i] = pos
		}
	}
	return out
}

func (g *runtimeUserInputsFlightGroup) invalidate(sessionID string) {
	if g == nil || sessionID == "" {
		return
	}
	g.mu.Lock()
	for k := range g.flights {
		if k.sessionID == sessionID {
			delete(g.flights, k)
		}
	}
	g.mu.Unlock()
}

func (g *runtimeUserInputsFlightGroup) do(ctx context.Context, key runtimeUserInputsFlightKey, fn func(context.Context) (proto.UserInputIndex, error)) (proto.UserInputIndex, error) {
	if err := ctx.Err(); err != nil {
		return proto.UserInputIndex{}, err
	}
	g.mu.Lock()
	if g.flights == nil {
		g.flights = make(map[runtimeUserInputsFlightKey]*runtimeUserInputsFlight)
	}
	f, joined := g.flights[key]
	if joined {
		f.waiters++
		g.mu.Unlock()
	} else {
		flightCtx, flightCancel := context.WithCancel(context.Background())
		f = &runtimeUserInputsFlight{
			done:    make(chan struct{}),
			cancel:  flightCancel,
			waiters: 1,
		}
		g.flights[key] = f
		g.mu.Unlock()

		go func() {
			var (
				res proto.UserInputIndex
				err error
			)
			// No recover: a panic here is the node's own scan failing, and it ends the node as it did when the scan ran
			// on the request's goroutine (archguard recover-site).
			defer func() {
				flightCancel()
				g.mu.Lock()
				f.finished = true
				if g.flights[key] == f {
					delete(g.flights, key)
				}
				f.res = res
				f.err = err
				close(f.done)
				g.mu.Unlock()
			}()
			res, err = fn(flightCtx)
		}()
	}

	select {
	case <-f.done:
		if f.err != nil {
			return proto.UserInputIndex{}, f.err
		}
		return cloneUserInputIndex(f.res), nil
	case <-ctx.Done():
		var cancelFlight context.CancelFunc
		g.mu.Lock()
		f.waiters--
		if f.waiters == 0 && !f.finished {
			if g.flights[key] == f {
				delete(g.flights, key)
			}
			cancelFlight = f.cancel
		}
		g.mu.Unlock()
		if cancelFlight != nil {
			cancelFlight()
		}
		return proto.UserInputIndex{}, ctx.Err()
	}
}

func (n *Node) callRuntimeUserInputs(ctx context.Context, h *runtimeConn, label string, p runtimeCallParams) (proto.UserInputIndex, error) {
	if h.quarantined() {
		return proto.UserInputIndex{}, runtimeextras.ErrRuntimeQuarantined(label)
	}
	read := func(callCtx context.Context, req any) (json.RawMessage, error) {
		cctx, cancel := context.WithTimeout(callCtx, runtimeCallTimeout)
		defer cancel()
		var out json.RawMessage
		err := h.peer.Call(cctx, "session.items", req, &out)
		if err != nil && !isRPCError(err) {
			err = fmt.Errorf("%s: %w", label, err)
		}
		return out, err
	}
	return n.collectRuntimeUserInputsCoalesced(ctx, h, p.SessionID, p.BeforeSeq, p.MetaOnly, p.Highlights, p.PendingToolUseIDs, p.StarredItemIDs, read)
}

// Runtime sessions use their existing item paging, without requiring #2071 or a new runtime SDK method.
// Companions that support compact_events return the full nav-relevant event slice in 1 RPC; older
// runtimes ignore compact_events and fall back seamlessly on page 1 without an extra probe RPC.
// The server reduces a complete, coherent read to the input index. A partial scan never supplies a total.
func (n *Node) runtimeUserInputs(ctx context.Context, sid string, before int, metaOnly bool, read func(any) (json.RawMessage, error)) (proto.UserInputIndex, error) {
	return n.collectRuntimeUserInputsCoalesced(ctx, nil, sid, before, metaOnly, false, nil, nil, func(_ context.Context, req any) (json.RawMessage, error) {
		return read(req)
	})
}

func (n *Node) runtimeUserInputsWithHighlights(ctx context.Context, sid string, before int, metaOnly bool, pendingToolUseIDs, starredItemIDs []string, read func(any) (json.RawMessage, error)) (proto.UserInputIndex, error) {
	return n.collectRuntimeUserInputsCoalesced(ctx, nil, sid, before, metaOnly, true, pendingToolUseIDs, starredItemIDs, func(_ context.Context, req any) (json.RawMessage, error) {
		return read(req)
	})
}

func (n *Node) collectRuntimeUserInputsCoalesced(ctx context.Context, conn *runtimeConn, sid string, before int, metaOnly, highlights bool, pendingToolUseIDs, starredItemIDs []string, read func(context.Context, any) (json.RawMessage, error)) (proto.UserInputIndex, error) {
	if sid == "" {
		return n.collectRuntimeUserInputs(ctx, sid, before, metaOnly, highlights, pendingToolUseIDs, starredItemIDs, read)
	}
	key := runtimeUserInputsFlightKey{
		conn:       conn,
		sessionID:  sid,
		beforeSeq:  before,
		metaOnly:   metaOnly,
		highlights: highlights,
	}
	if highlights {
		key.pendingKey = canonicalIDSetKey(pendingToolUseIDs)
		key.starredKey = canonicalIDSetKey(starredItemIDs)
	}
	return n.runtimeUserInputsFlights.do(ctx, key, func(flightCtx context.Context) (proto.UserInputIndex, error) {
		return n.collectRuntimeUserInputs(flightCtx, sid, before, metaOnly, highlights, pendingToolUseIDs, starredItemIDs, read)
	})
}

func (n *Node) collectRuntimeUserInputs(ctx context.Context, sid string, before int, metaOnly, highlights bool, pendingToolUseIDs, starredItemIDs []string, read func(context.Context, any) (json.RawMessage, error)) (proto.UserInputIndex, error) {
	var compact transcript.CompactInputIndex
	var hlCompact *transcript.CompactHighlightIndex
	var all []proto.Item
	history := ""
	useCompact := metaOnly && !highlights
	useCompactHighlights := metaOnly && highlights
	if useCompactHighlights {
		hlCompact = transcript.NewCompactHighlightIndex(pendingToolUseIDs, starredItemIDs)
	}
	firstPage := true
	for {
		if err := ctx.Err(); err != nil {
			return proto.UserInputIndex{}, err
		}
		params := map[string]any{"session_id": sid, "limit": 500, "lazy_images": true}
		if before > 0 {
			params["before_seq"] = before
		}
		if firstPage {
			params["user_inputs"] = true
			params["compact_events"] = true
			params["meta_only"] = metaOnly
			params["highlights"] = highlights
			if highlights {
				if len(pendingToolUseIDs) > 0 {
					params["pending_tool_use_ids"] = pendingToolUseIDs
				}
				if len(starredItemIDs) > 0 {
					params["starred_item_ids"] = starredItemIDs
				}
			}
		}
		raw, err := read(ctx, params)
		if err != nil {
			return proto.UserInputIndex{}, err
		}
		var page struct {
			Items             []proto.Item `json:"items"`
			HasMore           bool         `json:"has_more"`
			History           string       `json:"history"`
			UserInputsCompact bool         `json:"user_inputs_compact"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return proto.UserInputIndex{}, err
		}
		if history != "" && page.History != "" && history != page.History {
			return proto.UserInputIndex{}, errors.New("user input history changed")
		}
		if page.History != "" {
			history = page.History
		}
		visible := page.Items[:0]
		for _, it := range page.Items {
			if before <= 0 || it.Seq < before {
				visible = append(visible, it)
			}
		}
		sort.SliceStable(visible, func(i, j int) bool { return visible[i].Seq < visible[j].Seq })

		if page.UserInputsCompact {
			if !firstPage || page.HasMore {
				return proto.UserInputIndex{}, errors.New("compact user input response must be complete on the first page")
			}
			// Compact event slices omit non-nav items (such as CompactNotice) and may omit ts/full_size,
			// so never run mutating echoes.match/r.scanned/notifyEcho here; only apply read-only echo tags.
			visible = n.echoes.tagReadOnly(sid, echoInRuntime, visible)
			return buildRuntimeUserInputIndex(visible, history, metaOnly, highlights, pendingToolUseIDs, starredItemIDs), nil
		}
		firstPage = false
		visible, _ = n.echoedRuntimeItems(sid, visible)

		switch {
		case useCompact:
			compact.Add(visible)
		case useCompactHighlights:
			hlCompact.Add(visible)
		default:
			all = append(all, visible...)
		}
		if !page.HasMore {
			break
		}
		next := before
		for _, it := range visible {
			if next == 0 || it.Seq < next {
				next = it.Seq
			}
		}
		if next <= 0 || (before > 0 && next >= before) {
			return proto.UserInputIndex{}, errors.New("user input history made no progress")
		}
		before = next
	}
	if useCompact {
		return compact.Index(history), nil
	}
	if useCompactHighlights {
		return hlCompact.Index(history), nil
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
	return buildRuntimeUserInputIndex(all, history, metaOnly, highlights, pendingToolUseIDs, starredItemIDs), nil
}

func buildRuntimeUserInputIndex(items []proto.Item, history string, metaOnly, highlights bool, pendingToolUseIDs, starredItemIDs []string) proto.UserInputIndex {
	if metaOnly && !highlights {
		var compact transcript.CompactInputIndex
		compact.Add(items)
		return compact.Index(history)
	}
	var positions []proto.UserInputPosition
	if highlights {
		positions = transcript.UserInputPositionsWithHighlights(items, metaOnly, pendingToolUseIDs, starredItemIDs)
	} else {
		positions = transcript.UserInputPositions(items)
	}
	if positions == nil {
		positions = []proto.UserInputPosition{}
	}
	return proto.UserInputIndex{Total: len(positions), Inputs: positions, History: history}
}
