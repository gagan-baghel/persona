package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/inboxdelta"
)

// The merged GET /api/v1/inbox?since=<cursor> (#4740, docs/protocol/protocol.md "Inbox delta"). The cursor the apps
// hold is each manager's own cursor (assistant/inbox_delta.go), the managers in order: each manager is asked with its
// part, and the answer is a delta only when every manager's is. When one could not follow its cursor (it restarted,
// or the list it named is gone) the others are asked again without one, and the answer is the whole merged list with
// the new cursor: costly once, never wrong. A manager that fails, or knows no cursors (older), gets the request
// answered as without `since`: the whole list, no cursor, so the app asks the same way again. Items and removed ids
// are stamped with their manager, as the merge stamps items (writeMerged); items are localized there too.

func inboxOmitsFolded(q url.Values) bool {
	return q.Get("scope") == "" && q.Get("folded") == "omit"
}

// sinceAsked says whether r is a merged inbox request with `since`: no manager named, not an extension's, no body.
func sinceAsked(r *http.Request) bool {
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.ContentLength != 0 || !q.Has("since") || q.Get("source") != "" || q.Get("source_label") != "" {
		return false
	}
	named, err := impliedManager(r)
	return err == nil && named == "" && principalOf(r.Context()).Role != roleExtension
}

func (h *Hub) mergedInboxSince(w http.ResponseWriter, r *http.Request, key string, ask func(w http.ResponseWriter, r *http.Request, id string)) {
	if ids := h.listManagers(r.Context()); len(ids) > 0 && answerSince(w, r, key, ids, ask) {
		return
	}
	h.mergeList(w, sinceSet(r, nil), key, ask)
}

// sinceSet is r without a body, asking with since (none when nil).
func sinceSet(r *http.Request, since *string) *http.Request {
	q := r.URL.Query()
	if since == nil {
		q.Del("since")
	} else {
		q.Set("since", *since)
	}
	r2 := withBody(r, nil)
	r2.URL.RawQuery = q.Encode()
	return r2
}

// answerSince writes the merged answer of ids to r; false, having written nothing, when it is to be answered as
// without `since` (a manager was unavailable, or knows no cursors). A malformed bus gzip reply answers 502.
func answerSince(w http.ResponseWriter, r *http.Request, key string, ids []string, ask func(w http.ResponseWriter, r *http.Request, id string)) bool {
	q := r.URL.Query()
	omitFolded := inboxOmitsFolded(q)
	held := inboxdelta.Split(q.Get("since"), omitFolded, ids)
	// An older Hub forwards the empty cursor on a cold read. Preserve the explicit
	// zero only for a single manager, so a merged list cannot hide a partial peer.
	if q.Has("first") {
		if len(ids) == 1 && q.Get("first") == "50" && q.Get("since") == "0" && q.Get("sources") == "all" && q.Get("scope") == "" && !omitFolded && q.Get("chain") == "" {
			held = map[string]string{ids[0]: "0"}
		} else {
			q.Del("first")
			r = withBody(r, nil)
			r.URL.RawQuery = q.Encode()
		}
	}
	started := time.Now()
	var relay time.Duration
	answers := make([]listAnswer, len(ids))
	var bw *bufferedWriter
	heads, delta := inboxdelta.Collect(ids, held, func(i int, since string) (assistantwire.InboxSinceHead, bool) {
		id := ids[i]
		bw = newBufferedWriter()
		start := time.Now()
		ask(bw, sinceSet(r, &since), id)
		relay += time.Since(start)
		a := bw.listAnswer(id)
		var head assistantwire.InboxSinceHead
		if !a.ok() || json.Unmarshal(a.sinceMetadata(key), &head) != nil || head.Cursor == "" {
			return head, false
		}
		if head.Partial {
			if len(ids) != 1 || since != "0" || q.Get("first") != "50" || head.Delta {
				return head, false
			}
			if a.localize != nil {
				a.localize.slot.initial = true
			}
		}
		answers[i] = a
		return head, true
	})
	if heads == nil {
		return bw.writeBusDecodeFailure(w)
	}
	stamp := func(top map[string]json.RawMessage) {
		inboxdelta.Stamp(top, ids, heads, omitFolded, delta)
	}
	set := inboxStoredSourceMerge(key, answers)
	base, out := mergeScanned(key, answers, set, func(members []jsonMember) []jsonMember {
		// Stamp only localized metadata. Rows already have the same escaping
		// as json.Marshal, so never encode the list a second time.
		top := make(map[string]json.RawMessage, len(members))
		for _, m := range members {
			top[string(m.key)] = m.val
		}
		stamp(top)
		raw, err := json.Marshal(top)
		if err != nil {
			return nil
		}
		sorted, _, _ := jsonMembers(raw, 0, nil)
		return sorted
	})
	if base == nil {
		// Unusual keys or list shapes need the original decoding semantics.
		merged := newBufferedWriter()
		writeDecoded(merged, key, answers, set)
		var top map[string]json.RawMessage
		if merged.status != http.StatusOK || json.Unmarshal(merged.body.Bytes(), &top) != nil || top == nil {
			return false
		}
		stamp(top)
		raw, err := json.Marshal(top)
		if err != nil {
			return false
		}
		out = append(raw, '\n')
	} else if base.status != http.StatusOK {
		return false
	}
	if len(answers) == 1 {
		for _, v := range answers[0].header.Values("Server-Timing") {
			w.Header().Add("Server-Timing", v)
		}
	}
	w.Header().Add("Server-Timing", fmt.Sprintf("inbox_relay;dur=%.3f, inbox_merge;dur=%.3f", float64(relay.Microseconds())/1000, float64((time.Since(started)-relay).Microseconds())/1000))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
	return true
}

// sinceMetadata leaves out the rows when the scan preserves the head.
// A struct decoder folds case, so e.g. CURSOR and cursor must be read
// in their original order, before the scan's key sort.
func (a *listAnswer) sinceMetadata(key string) []byte {
	s, use := a.rawScan(key)
	if use != scanMerge || slices.ContainsFunc(s.members, func(m jsonMember) bool {
		return bytes.ContainsAny(m.key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	}) {
		return a.body
	}
	return s.topJSON()
}
