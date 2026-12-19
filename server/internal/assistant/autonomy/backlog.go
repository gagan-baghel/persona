package autonomy

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// BacklogItem holds minimal read-only metadata for formatting supervisor backlog hints.
type BacklogItem struct {
	id             string
	title          string
	priority       string
	ownerRequested bool
}

// NewBacklogItem constructs a read-only backlog item descriptor.
func NewBacklogItem(id, title, priority string) BacklogItem {
	return BacklogItem{id: id, title: title, priority: priority}
}

// WithOwnerRequested marks whether this backlog item is elevated as a verified owner request.
func (b BacklogItem) WithOwnerRequested(v bool) BacklogItem {
	b.ownerRequested = v
	return b
}

// TodoPriorityRank orders high (0), normal/empty (1), low (2).
func TodoPriorityRank(priority string) int {
	switch strings.ToLower(strings.TrimSpace(priority)) {
	case "high":
		return 0
	case "low":
		return 2
	default:
		return 1
	}
}

// FormatSupervisorBacklogHint formats the compact open-backlog advisory appended to supervision tool results.
func FormatSupervisorBacklogHint(ready []BacklogItem, limit, active, capLimit int, waitVerdict string) string {
	shown := ready
	extra := 0
	if limit > 0 && len(shown) > limit {
		extra = len(shown) - limit
		shown = shown[:limit]
	}
	var b strings.Builder
	if capLimit <= 0 {
		fmt.Fprintf(&b, "\nOpen unstarted backlog in this direction (%d ready, active agents %d (unlimited)):", len(ready), active)
	} else {
		fmt.Fprintf(&b, "\nOpen unstarted backlog in this direction (%d ready, active agents %d/%d):", len(ready), active, capLimit)
	}
	for _, todo := range shown {
		title := clipRunes(oneLine(todo.title), 80)
		var tags string
		if todo.ownerRequested {
			tags += " [owner-requested]"
		}
		if strings.ToLower(strings.TrimSpace(todo.priority)) == "high" {
			tags += " [high]"
		}
		fmt.Fprintf(&b, "\n- [%s]%s %q", todo.id, tags, title)
	}
	if extra > 0 {
		fmt.Fprintf(&b, "\n(+%d more ready)", extra)
	}
	if waitVerdict != "" {
		fmt.Fprintf(&b, "\nThis task is now waiting (%s) while direction capacity is open; you may dispatch the next independent ready item now or wait silently.", waitVerdict)
	} else {
		b.WriteString("\nYou may dispatch the next item now or finish silently.")
	}
	return b.String()
}

// BacklogHintDigest computes the compact dedup key for ready backlog items.
func BacklogHintDigest(ready []BacklogItem, limit int) string {
	shown := ready
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d:", len(ready))
	for i, todo := range shown {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(todo.id)
	}
	return b.String()
}

// WorkQueueItem describes one active or queued task rendered into <persona-work-queue>.
type WorkQueueItem struct {
	id      string
	title   string
	machine string
	path    string
	at      time.Time
}

// NewWorkQueueItem builds a WorkQueueItem with clipped single-line title and optional sort timestamp.
func NewWorkQueueItem(id, title, machine, path string, maxTitleRunes int) WorkQueueItem {
	return WorkQueueItem{
		id:      id,
		title:   clipRunes(oneLine(title), maxTitleRunes),
		machine: machine,
		path:    path,
	}
}

// WithTimestamp attaches the creation or enqueue timestamp used by SortWorkQueueItems.
func (w WorkQueueItem) WithTimestamp(at time.Time) WorkQueueItem {
	w.at = at
	return w
}

// SortWorkQueueItems sorts items deterministically by timestamp ascending, breaking ties by ID.
func SortWorkQueueItems(items []WorkQueueItem) {
	slices.SortFunc(items, func(a, b WorkQueueItem) int {
		if !a.at.Equal(b.at) {
			if a.at.Before(b.at) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
}

// PruneTimestampMap evicts expired entries and oldest entries from m when len(m) >= maxEntries.
func PruneTimestampMap[V any](m map[string]V, maxEntries int, incomingKey string, now time.Time, cooldown time.Duration, atFn func(V) time.Time) {
	if _, exists := m[incomingKey]; exists || len(m) < maxEntries {
		return
	}
	for k, v := range m {
		if now.Sub(atFn(v)) >= cooldown {
			delete(m, k)
		}
	}
	for len(m) >= maxEntries {
		oldestKey := ""
		var oldestAt time.Time
		for k, v := range m {
			at := atFn(v)
			if oldestKey == "" || at.Before(oldestAt) || (at.Equal(oldestAt) && k < oldestKey) {
				oldestKey, oldestAt = k, at
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m, oldestKey)
	}
}

// FormatResourceLine renders one resource status line for <persona-work-queue>.
func FormatResourceLine(id string, capacity, running, slots, waiting int, hasQueue, unknown bool) string {
	switch {
	case hasQueue:
		if slots <= 0 {
			slots = capacity
		}
		return fmt.Sprintf("%s %d/%d running, %d waiting", id, running, slots, waiting)
	case unknown:
		return fmt.Sprintf("%s unknown (cap %d)", id, capacity)
	default:
		return fmt.Sprintf("%s idle (cap %d)", id, capacity)
	}
}

// FormatScheduledWorkQueue formats the bounded <persona-work-queue> block for scheduled rounds.
func FormatScheduledWorkQueue(active, queued []WorkQueueItem, resLines []string, maxRunes int) string {
	return FormatScheduledWorkQueueWithPrefix(nil, active, queued, resLines, maxRunes)
}

// FormatScheduledWorkQueueWithPrefix formats the bounded <persona-work-queue> block with optional leading lines
// ahead of the active/queued/resource lines. The block is cut from its end, so leading lines survive truncation.
func FormatScheduledWorkQueueWithPrefix(prefix []string, active, queued []WorkQueueItem, resLines []string, maxRunes int) string {
	var lines []string
	lines = append(lines, prefix...)
	if len(active) == 0 {
		lines = append(lines, "Active tasks: 0")
	} else {
		var parts []string
		limit := min(len(active), 5)
		for _, it := range active[:limit] {
			parts = append(parts, fmt.Sprintf("[%s] %q", it.id, it.title))
		}
		line := fmt.Sprintf("Active tasks (%d): %s", len(active), strings.Join(parts, "; "))
		if len(active) > limit {
			line += fmt.Sprintf(" (+%d more)", len(active)-limit)
		}
		lines = append(lines, line)
	}
	if len(queued) == 0 {
		lines = append(lines, "Workspace queue: 0")
	} else {
		var parts []string
		limit := min(len(queued), 4)
		for _, it := range queued[:limit] {
			loc := strings.Trim(strings.Join([]string{it.machine, it.path}, ":"), ":")
			if loc != "" {
				parts = append(parts, fmt.Sprintf("[%s] %q (%s)", it.id, it.title, loc))
			} else {
				parts = append(parts, fmt.Sprintf("[%s] %q", it.id, it.title))
			}
		}
		line := fmt.Sprintf("Workspace queue (%d): %s", len(queued), strings.Join(parts, "; "))
		if len(queued) > limit {
			line += fmt.Sprintf(" (+%d more)", len(queued)-limit)
		}
		lines = append(lines, line)
	}
	if len(resLines) > 0 {
		lines = append(lines, "Shared resources: "+strings.Join(resLines, "; "))
	}

	const openTag = "<persona-work-queue>\n"
	const closeTag = "\n</persona-work-queue>"
	body := strings.Join(lines, "\n")
	maxBody := maxRunes - utf8.RuneCountInString(openTag) - utf8.RuneCountInString(closeTag)
	if utf8.RuneCountInString(body) > maxBody {
		runes := []rune(body)
		if maxBody > 3 {
			body = string(runes[:maxBody-3]) + "..."
		} else if maxBody > 0 {
			body = string(runes[:maxBody])
		} else {
			body = ""
		}
	}
	return openTag + body + closeTag
}
