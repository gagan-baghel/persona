package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

type toolsListedKey struct{}

const pinnedLoadingMeta = "persona/pinned"

type toolSnapshot struct {
	Tools        []map[string]any
	WorkGuide    map[string]bool
	Revision     string
	Session      string
	OpIDDedup    bool
	ToolLanguage string
	Generation   uint64
	// Fold is the protocol-layer in-process discovery snapshot when the upstream reply engaged folding. Tools stays the
	// advertised list (core + meta-tools); Fold.entries holds every permitted folded tool for persona_tools_search
	// and the call validation. It is intentionally excluded from fingerprint: a change inside the folded set must not
	// refresh the client's tools/list (prompt-cache prefix stability, #23568).
	Fold     *foldState
	SOTA     *sotaCatalogState
	Promoted []string
}

func (s toolSnapshot) listResult() map[string]any {
	out := map[string]any{"tools": s.Tools}
	if s.SOTA != nil {
		out["_meta"] = map[string]bool{"persona/toolBudgetApplied": true}
	}
	return out
}

// listAdvertisement compares the effective directory last sent or notified on this connection. Search,
// watch, and explicit lists use the same record so equivalent results never trigger a second refresh.
type listAdvertisement struct{ last *toolSnapshot }

func (a *listAdvertisement) sent(snapshot toolSnapshot) { a.last = &snapshot }

func (a *listAdvertisement) changed(snapshot toolSnapshot) bool {
	if a.last == nil {
		// The first list never reached the client. Its first non-empty recovery snapshot is exactly the change the
		// client must hear about; an empty directory is not worth a notification and leaves this state pending.
		if len(snapshot.Tools) == 0 {
			return false
		}
		a.sent(snapshot)
		return true
	}
	before := *a.last
	a.sent(snapshot)
	includeDescription := snapshot.ToolLanguage == "" || snapshot.ToolLanguage != before.ToolLanguage
	return (snapshot.SOTA != nil) != (before.SOTA != nil) ||
		snapshot.fingerprint(includeDescription) != before.fingerprint(includeDescription)
}

// fingerprint compares advertised names, schemas, and loading marks independently of list order. Prose is compared
// on an explicit locale change, or when a legacy peer leaves the locale unknown.
func (s toolSnapshot) fingerprint(includeDescription bool) string {
	items := make([]string, 0, len(s.Tools))
	for _, tool := range s.Tools {
		definition := map[string]any{"name": tool["name"], "inputSchema": tool["inputSchema"]}
		if meta, ok := tool["_meta"].(map[string]any); ok {
			if meta["anthropic/alwaysLoad"] == true {
				definition["alwaysLoad"] = true
			}
			if meta[pinnedLoadingMeta] == true {
				definition["pinned"] = true
			}
		}
		if includeDescription {
			definition["description"] = tool["description"]
		}
		b, _ := json.Marshal(definition)
		items = append(items, string(b))
	}
	slices.Sort(items)
	return strings.Join(items, "\n")
}

// watchBootstrapBackoff bounds full-list retries after the first list failed. Tests replace this slice with short
// delays; production waits one second first so a transient hub stall does not become a thundering retry loop.
var watchBootstrapBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

func bootstrapWatchDelay(attempt int) time.Duration {
	if len(watchBootstrapBackoff) == 0 {
		return time.Second
	}
	if attempt >= len(watchBootstrapBackoff) {
		attempt = len(watchBootstrapBackoff) - 1
	}
	return watchBootstrapBackoff[max(attempt, 0)]
}

func waitWatchRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// A single long poll per MCP process waits on task-link changes, with a heartbeat
// for late pane identity. Errors retain the last list and retry with bounded
// backoff, so a hub/node restart cannot permanently remove the leader's tools.
// When the first list failed, the zero snapshot starts a bootstrap phase: retry a
// full discovery until one answer arrives, advertise it, then use its revision.
func watchTools(ctx context.Context, snapshot toolSnapshot, onUpdate func(toolSnapshot)) {
	backoff := time.Second
	bootstrap := snapshot.Revision == ""
	attempt := 0
	for ctx.Err() == nil {
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		next, err := listToolsOnce(callCtx, snapshot)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errSupersededCatalog) {
			snapshot = sotaState(ctx).current()
			onUpdate(snapshot)
			bootstrap = snapshot.Revision == ""
			continue
		}
		if err != nil {
			delay := backoff
			if bootstrap {
				delay = bootstrapWatchDelay(attempt)
				attempt++
			}
			if !waitWatchRetry(ctx, delay) {
				return
			}
			if !bootstrap {
				backoff = min(2*backoff, 30*time.Second)
			}
			continue
		}
		if next.Revision == "" {
			if bootstrap {
				// The recovered node is older and has no revision watch. Advertise the recovered full list once and
				// preserve that peer's original one-shot behavior instead of polling it forever.
				onUpdate(next)
				return
			}
			// A temporary rollback can remove watch support. Keep the last cursor
			// and retry slowly so a later upgrade does not strand this session.
			if !waitWatchRetry(ctx, backoff) {
				return
			}
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		onUpdate(next)
		snapshot, backoff = next, time.Second
		bootstrap, attempt = false, 0
	}
}
