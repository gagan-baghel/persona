package sessioncache

import (
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhistory/historywire"
)

// HistoryKeep is how long an extension's or scoped token may read a history row it was given (in memory only and at
// most HistoryReadMax; a restart forgets them; listing the window again restores them).
const HistoryKeep = 24 * time.Hour

// HistoryReadMax is the in-memory grant cap; a var so tests can exercise the eviction path without 100k rows.
var HistoryReadMax = 100_000

// HistoryReads remembers the history rows an extension's or scoped token was last given, so it may read them
// afterwards though the live list does not contain them.
type HistoryReads struct {
	mu sync.Mutex
	at map[string]time.Time // machine + "\x00" + session id → when last given
}

// Remember grants machine/sid until now+HistoryKeep, evicting stale and oldest entries at the cap.
func (r *HistoryReads) Remember(machine, sid string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at == nil {
		r.at = map[string]time.Time{}
	}
	key := machine + "\x00" + sid
	if len(r.at) >= HistoryReadMax {
		for k, at := range r.at {
			if now.Sub(at) > HistoryKeep {
				delete(r.at, k)
			}
		}
		// Still full of fresh grants (a very large multi-machine backfill): make room by evicting the oldest
		// entries instead of resetting the whole map, which would revoke grants the current scan just gave and
		// turn the extension's item reads back into 404s. A refresh of an existing key needs no room.
		if _, exists := r.at[key]; !exists {
			for len(r.at) >= HistoryReadMax {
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

// Readable reports whether machine/sid was granted within HistoryKeep of now.
func (r *HistoryReads) Readable(machine, sid string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.at[machine+"\x00"+sid]
	return ok && now.Sub(at) <= HistoryKeep
}

// historyResponse is the GET /api/v1/sessions?include_inactive=1 answer envelope.
type historyResponse struct {
	Sessions []historywire.Row `json:"sessions"`
	History  historyMeta       `json:"history"`
}

// HistoryResponse is the exported alias.
type HistoryResponse = historyResponse

// historyMeta is the window/cursor/source metadata beside the merged rows.
type historyMeta struct {
	Since      string                    `json:"since"`
	Until      string                    `json:"until"`
	Complete   bool                      `json:"complete"`
	NextCursor string                    `json:"next_cursor"`
	Sources    []historywire.SourceState `json:"sources"`
}

// HistoryMeta is the exported alias.
type HistoryMeta = historyMeta

// HistoryModeValues parses the repeated include_inactive query value (the net/http url.Values map the handler has).
func HistoryModeValues(values []string) (bool, error) {
	if len(values) == 0 {
		return false, nil
	}
	if len(values) != 1 {
		return false, errors.New("include_inactive must have exactly one value")
	}
	switch values[0] {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	}
	return false, errors.New("include_inactive must be 1 or 0")
}
