package histguard

import (
	"context"
	"encoding/json"
)

// ActiveLogicalState captures the active physical segment of a logical conversation for source-history tracking.
type ActiveLogicalState struct {
	logicalMachine string
	logicalSession string
	logicalHistory string
	clearFloorSeq  *int
	sourceMachine  string
	sourceSession  string
	sourceHistory  string
	offset         int
}

// NewActiveLogicalState constructs an ActiveLogicalState snapshot.
func NewActiveLogicalState(
	logicalMachine, logicalSession, logicalHistory string,
	clearFloorSeq *int,
	sourceMachine, sourceSession, sourceHistory string,
	offset int,
) ActiveLogicalState {
	return ActiveLogicalState{
		logicalMachine: logicalMachine,
		logicalSession: logicalSession,
		logicalHistory: logicalHistory,
		clearFloorSeq:  clearFloorSeq,
		sourceMachine:  sourceMachine,
		sourceSession:  sourceSession,
		sourceHistory:  sourceHistory,
		offset:         offset,
	}
}

// RewriteSessionIdentity stamps logical machine_id/session_id onto an event map and marshals it.
func RewriteSessionIdentity(p map[string]json.RawMessage, logicalMachine, logicalSession string) (json.RawMessage, error) {
	p["session_id"], _ = json.Marshal(logicalSession)
	if _, ok := p["machine_id"]; ok {
		p["machine_id"], _ = json.Marshal(logicalMachine)
	}
	return json.Marshal(p)
}

// RewriteWatchParams rewrites a stored session.watch payload for a newly activated segment.
func RewriteWatchParams(watch json.RawMessage, sessionID, sourceHistory string) map[string]any {
	var p map[string]any
	_ = json.Unmarshal(watch, &p)
	if p == nil {
		p = map[string]any{}
	}
	p["session_id"], p["since_seq"], p["history"] = sessionID, 0, sourceHistory
	return p
}

// BridgeEvent builds a zero-width session.items tip-reset payload carrying the rotated logical history token
// so subscribed clients perform a non-destructive reload without wiping visible items.
func BridgeEvent(sessionID, history string, seq int, clearFloorSeq *int) map[string]any {
	if seq < 0 {
		seq = 0
	}
	bridge := map[string]any{
		"session_id": sessionID,
		"items":      []struct{}{},
		"history":    history,
		"from_seq":   seq,
		"to_seq":     seq,
	}
	if clearFloorSeq != nil {
		bridge["clear_floor_seq"] = clearFloorSeq
	}
	return bridge
}

// ProjectItemsPayload rewrites a physical session.items payload map into the logical conversation's coordinate space
// (items, from_seq/to_seq span, optional committed_to_seq watermark, logical history token, and clear_floor_seq).
func ProjectItemsPayload[Item any](
	p map[string]json.RawMessage,
	rawItems []Item,
	fromSeq, toSeq, committedToSeq *int,
	offset int,
	logicalHistory string,
	clearFloorSeq *int,
	projectItem func(Item) (Item, bool, error),
	projectSpan func(from, to int) (int, int, error),
) bool {
	items := make([]Item, 0, len(rawItems))
	for _, it := range rawItems {
		projected, visible, err := projectItem(it)
		if err != nil {
			return false
		}
		if visible {
			items = append(items, projected)
		}
	}
	p["items"], _ = json.Marshal(items)
	var logicalTo *int
	if fromSeq != nil && toSeq != nil {
		from, to, err := projectSpan(*fromSeq, *toSeq)
		if err != nil {
			return false
		}
		p["from_seq"], _ = json.Marshal(from)
		p["to_seq"], _ = json.Marshal(to)
		logicalTo = &to
	}
	if committedToSeq != nil {
		c := offset + *committedToSeq
		if c >= 0 && (logicalTo == nil || c < *logicalTo) {
			p["committed_to_seq"], _ = json.Marshal(c)
		} else {
			delete(p, "committed_to_seq")
		}
	}
	p["history"], _ = json.Marshal(logicalHistory)
	if clearFloorSeq != nil {
		p["clear_floor_seq"], _ = json.Marshal(clearFloorSeq)
	}
	return true
}

// PhysicalRevisions extracts the physical session revision map from a sessions.revs payload.
func PhysicalRevisions(raw json.RawMessage) map[string]int64 {
	var p struct {
		Revs map[string]int64 `json:"revs"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	return p.Revs
}

// ProjectRevs maps physical session revisions onto logical root conversations.
func ProjectRevs(raw json.RawMessage, resolve func(sid string, rev int64) (root, id string, value int64, ok bool)) (map[string]map[string]int64, bool) {
	var p struct {
		Revs map[string]int64 `json:"revs"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil, false
	}
	byMachine := map[string]map[string]int64{}
	for sid, rev := range p.Revs {
		root, id, value, ok := resolve(sid, rev)
		if !ok {
			continue
		}
		if byMachine[root] == nil {
			byMachine[root] = map[string]int64{}
		}
		byMachine[root][id] = value
	}
	return byMachine, true
}

// TailGeneration decodes a minimal session.items response to extract its authoritative history token and end seq.
func TailGeneration(raw json.RawMessage) (history string, endSeq int, ok bool) {
	var tail struct {
		History string `json:"history"`
		ToSeq   *int   `json:"to_seq"`
		Items   []struct {
			Seq int `json:"seq"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &tail) != nil {
		return "", 0, false
	}
	if tail.ToSeq != nil {
		endSeq = *tail.ToSeq
	} else if n := len(tail.Items); n > 0 {
		endSeq = tail.Items[n-1].Seq
	}
	return tail.History, endSeq, true
}

// RefreshSourceHistory verifies a physical source-history mismatch hint via an authoritative pull before rotating
// the logical conversation's generation. Stale delayed hints never roll back SourceHistory; confirmed rotations
// emit a lightweight tip-reset bridge event immediately so subscribed clients reload in real time.
func RefreshSourceHistory(
	ctx context.Context,
	hintHistory string,
	load func(context.Context) (ActiveLogicalState, bool),
	pullRaw func(ctx context.Context, sourceMachine, sourceSession string) (json.RawMessage, error),
	observe func(ctx context.Context, sourceMachine, sourceSession, history string) error,
	onChanged func(),
	emit func(logicalMachine string, payload map[string]any),
) bool {
	cur, ok := load(ctx)
	if !ok || cur.sourceHistory == "" || (hintHistory != "" && hintHistory == cur.sourceHistory) {
		return false
	}
	raw, err := pullRaw(ctx, cur.sourceMachine, cur.sourceSession)
	if err != nil {
		return false
	}
	tailHistory, endSeq, ok := TailGeneration(raw)
	if !ok || tailHistory == "" || tailHistory == cur.sourceHistory {
		return false
	}
	if err := observe(ctx, cur.sourceMachine, cur.sourceSession, tailHistory); err != nil {
		return false
	}
	if onChanged != nil {
		onChanged()
	}
	updated, ok := load(ctx)
	if !ok || updated.logicalHistory == "" || updated.logicalHistory == cur.logicalHistory {
		return false
	}
	if emit != nil {
		emit(updated.logicalMachine, BridgeEvent(updated.logicalSession, updated.logicalHistory, updated.offset+endSeq, updated.clearFloorSeq))
	}
	return true
}

// ObserveLogicalSource runs observe and emits a lightweight tip-reset bridge event when a physical history
// generation change (prevStoredHistory != sourceHistory) rotates the active logical conversation's history token.
// When prevStoredHistory is empty or unchanged, it avoids extra logical lookups on steady-state sweeps.
func ObserveLogicalSource(
	ctx context.Context,
	prevStoredHistory string,
	sourceHistory string,
	endSeq int,
	load func(context.Context) (ActiveLogicalState, bool),
	observe func(context.Context) error,
	onChanged func(),
	emit func(logicalMachine string, payload map[string]any),
) error {
	if prevStoredHistory == "" || sourceHistory == "" || prevStoredHistory == sourceHistory {
		if err := observe(ctx); err != nil {
			return err
		}
		// Equal non-empty generations changed no segment identity; observing the revision below keeps the activity
		// fresh without invalidating the whole logical index on every steady-state history sweep.
		if onChanged != nil && (prevStoredHistory == "" || sourceHistory == "") {
			onChanged()
		}
		return nil
	}
	prev, prevOK := load(ctx)
	if err := observe(ctx); err != nil {
		return err
	}
	if onChanged != nil {
		onChanged()
	}
	if !prevOK || prev.sourceHistory == sourceHistory {
		return nil
	}
	updated, ok := load(ctx)
	if !ok || updated.logicalHistory == "" || updated.logicalHistory == prev.logicalHistory {
		return nil
	}
	if emit != nil {
		emit(updated.logicalMachine, BridgeEvent(updated.logicalSession, updated.logicalHistory, updated.offset+endSeq, updated.clearFloorSeq))
	}
	return nil
}
