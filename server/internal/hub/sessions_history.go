package hub

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhistory/historyread"
	"github.com/nwverse/persona/server/internal/sessionhistory/historywire"
	"github.com/nwverse/persona/server/internal/transcript"
)

// GET /api/v1/sessions?include_inactive=1&since=…: sessions active in a time window, archived, finished and offline
// ones too (docs/protocol/protocol.md "Session history"). The hub only relays: each machine's node lists its sources
// (sessions.history) and the hub merges the machines' pages newest first. History rows are only read: they never
// enter the live list, never make anything unread and never wake supervision.

// historyMachineTimeout bounds one machine's answer to one page.
var historyMachineTimeout = 45 * time.Second

// An extension's or scoped token reads only the conversations the live list has (extensionReadable). A history row it
// was given is readable too, for historyReadKeep after it was last given: the hub remembers which, in memory only and
// at most historyReadMax (a restart forgets them; listing the window again restores them).
const (
	historyReadKeep = 24 * time.Hour
)

// historyReadMax is the in-memory grant cap; a var so tests can exercise the eviction path without 100k rows.
var historyReadMax = 100_000

type historyReads struct {
	mu sync.Mutex
	at map[string]time.Time // machine + "\x00" + session id → when last given
}

func (r *historyReads) remember(machine, sid string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at == nil {
		r.at = map[string]time.Time{}
	}
	key := machine + "\x00" + sid
	if len(r.at) >= historyReadMax {
		for k, at := range r.at {
			if now.Sub(at) > historyReadKeep {
				delete(r.at, k)
			}
		}
		// Still full of fresh grants (a very large multi-machine backfill): make room by evicting the oldest
		// entries instead of resetting the whole map, which would revoke grants the current scan just gave and
		// turn the extension's item reads back into 404s. A refresh of an existing key needs no room.
		if _, exists := r.at[key]; !exists {
			for len(r.at) >= historyReadMax {
				oldestKey, oldestAt := "", time.Time{}
				for k, at := range r.at {
					if oldestKey == "" || at.Before(oldestAt) {
						oldestKey, oldestAt = k, at
					}
				}
				if oldestKey == "" {
					break
				}
				delete(r.at, oldestKey)
			}
		}
	}
	r.at[key] = now
}

func (r *historyReads) readable(machine, sid string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.at[machine+"\x00"+sid]
	return ok && now.Sub(at) <= historyReadKeep
}

// historyMode reports whether a list request asks for history; an include_inactive that is neither on nor off is an
// error, as the indexed list refuses a malformed parameter rather than answering something else.
func historyMode(r *http.Request) (bool, error) {
	v, ok := r.URL.Query()["include_inactive"]
	if !ok {
		return false, nil
	}
	if len(v) != 1 {
		return false, errors.New("include_inactive must have exactly one value")
	}
	switch v[0] {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	}
	return false, errors.New("include_inactive must be 1 or 0")
}

type historyResponse struct {
	Sessions []historywire.Row `json:"sessions"`
	History  historyMeta       `json:"history"`
}

type historyMeta struct {
	Since      string                    `json:"since"`
	Until      string                    `json:"until"`
	Complete   bool                      `json:"complete"`
	NextCursor string                    `json:"next_cursor"`
	Sources    []historywire.SourceState `json:"sources"`
}

func (h *Hub) historySessions(w http.ResponseWriter, r *http.Request, named string) {
	v := r.URL.Query()
	for _, k := range []string{"since", "until", "cursor", "limit", "machine_id"} {
		if len(v[k]) > 1 {
			sessionListErr(w, errors.New(k+" must have exactly one value"))
			return
		}
	}
	limit := 0
	if s := v.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			sessionListErr(w, errors.New("limit must be a positive integer"))
			return
		}
		limit = n
	}
	q, err := historywire.Parse(v.Get("since"), v.Get("until"), v.Get("cursor"), limit, time.Now())
	if err != nil {
		sessionListErr(w, err)
		return
	}
	mid := v.Get("machine_id")
	em := extensionManager(r) // an extension's token: its manager's machines only
	if em != "" && mid != "" && h.machineOwner(mid) != em {
		writeErrCode(w, http.StatusForbidden, codeOtherManager, errOtherManager)
		return
	}
	noSpaces := h.spacesHidden(r)
	var machines []historyread.Machine
	for _, m := range h.machinesNow() {
		owner := h.machineOwner(m.cfg.ID)
		if mid != "" && m.cfg.ID != mid || em != "" && owner != em || named != "" && owner != named {
			continue
		}
		machines = append(machines, h.historyMachine(m, owner, noSpaces))
	}
	ans := historyread.Machines(r.Context(), q, machines)
	if restrictedAgentData(r) {
		now := time.Now()
		for _, r := range ans.Rows {
			h.historyReads.remember(r.Session.MachineID, r.Session.SessionID, now)
		}
	}
	writeJSON(w, historyResponse{Sessions: ans.Rows, History: historyMeta{
		Since: q.Since.UTC().Format(time.RFC3339Nano), Until: q.Until.UTC().Format(time.RFC3339Nano),
		Complete: ans.Complete, NextCursor: ans.NextCursor, Sources: ans.Sources,
	}})
}

// historyMachine applies the caller's visibility rules before paging. Deleted sessions are absent from all history.
// Extensions and scoped clients cannot see space conversations either (extension_private.go).
func (h *Hub) historyMachine(m *Machine, manager string, noSpaces bool) historyread.Machine {
	deleted := h.deletedAt(m.cfg.ID)
	return historyread.NewMachine(m.cfg.ID, func(ctx context.Context, params map[string]any) (historywire.Answer, error) {
		ctx, cancel := context.WithTimeout(ctx, historyMachineTimeout)
		defer cancel()
		var ans historywire.Answer
		if err := m.call(ctx, "sessions.history", params, &ans); err != nil {
			return historywire.Answer{}, err
		}
		visible := ans.Rows[:0]
		for _, r := range ans.Rows {
			if r.Session.IsDeleted() || sessionHiddenByDeletion(r.Session, deleted) || noSpaces && spaceSession(&r.Session) {
				continue
			}
			r.Session.Manager = manager
			// A node from before titles were cut sends its agents' titles whole, an opening prompt among them (#16343).
			r.Session.Title = transcript.ListTitle(r.Session.Title)
			visible = append(visible, r)
		}
		ans.Rows = visible
		return ans, nil
	})
}
