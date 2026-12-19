package autonomy

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Patrol lines in the scheduled-round work queue and the split unattended report.

const (
	// PatrolListed bounds the sample entries named on each patrol line.
	PatrolListed = 3
	// PatrolTitleRunes bounds displayed to-do titles on patrol lines.
	PatrolTitleRunes = 30
	// PatrolNameRunes bounds displayed direction names and outcomes on patrol lines.
	PatrolNameRunes = 24
	// PatrolLineRunes bounds each rendered patrol line.
	PatrolLineRunes = 230
	// PatrolStarvingAfter is how long a ready direction must go without a wake to be marked starving.
	PatrolStarvingAfter = time.Hour
	// PatrolWaitingAfter is how long an untouched waiting to-do must sit before being reported.
	PatrolWaitingAfter = 7 * 24 * time.Hour
	// UnattendedListed bounds total named entries across the split unattended report.
	UnattendedListed = 10
)

// PatrolCandidate carries the read-only fields of one open non-personal task needed to build patrol lines.
type PatrolCandidate struct {
	id            string
	title         string
	dirName       string
	halfMoved     bool
	ownerless     bool
	waiting       bool
	createdAt     time.Time
	lastTouchedAt time.Time
}

// NewPatrolCandidate builds a PatrolCandidate for BuildPatrolLines.
func NewPatrolCandidate(id, title, dirName string, ownerless, halfMoved, waiting bool, createdAt, lastTouchedAt time.Time) PatrolCandidate {
	return PatrolCandidate{
		id:            id,
		title:         title,
		dirName:       dirName,
		ownerless:     ownerless,
		halfMoved:     halfMoved,
		waiting:       waiting,
		createdAt:     createdAt,
		lastTouchedAt: lastTouchedAt,
	}
}

func patrolTitle(title string) string {
	return fmt.Sprintf("%q", clipRunes(oneLine(title), PatrolTitleRunes))
}
func patrolName(name string) string {
	return fmt.Sprintf("%q", clipRunes(oneLine(name), PatrolNameRunes))
}

// FormatPatrolLine renders one patrol counter line with up to PatrolListed items and an overflow count.
func FormatPatrolLine(label string, items []string) string {
	if len(items) == 0 {
		return label + ": 0"
	}
	line := fmt.Sprintf("%s (%d): %s", label, len(items), strings.Join(items[:min(len(items), PatrolListed)], "; "))
	if more := len(items) - PatrolListed; more > 0 {
		line += fmt.Sprintf(" (+%d more)", more)
	}
	return clipRunes(line, PatrolLineRunes)
}

// BuildPatrolLines builds the four scheduled-round patrol lines (ownerless, starving directions, half-moved, waiting > 7 days).
func BuildPatrolLines(candidates []PatrolCandidate, status *assistantwire.SelfCheckAutopullStatus, oldestReady map[string]time.Time, firstSweepAt, now time.Time) []string {
	type item struct {
		id        string
		text      string
		createdAt time.Time
	}
	var ownerless, halfMoved, waiting []item
	for _, c := range candidates {
		if c.ownerless {
			ownerless = append(ownerless, item{id: c.id, text: patrolTitle(c.title), createdAt: c.createdAt})
		}
		if c.halfMoved {
			halfMoved = append(halfMoved, item{id: c.id, text: patrolTitle(c.title) + " -> " + patrolName(c.dirName), createdAt: c.createdAt})
		}
		if c.waiting && !c.lastTouchedAt.IsZero() && now.Sub(c.lastTouchedAt) > PatrolWaitingAfter {
			waiting = append(waiting, item{id: c.id, text: patrolTitle(c.title), createdAt: c.createdAt})
		}
	}
	texts := func(items []item) []string {
		slices.SortFunc(items, func(a, b item) int { return cmp.Or(a.createdAt.Compare(b.createdAt), cmp.Compare(a.id, b.id)) })
		out := make([]string, len(items))
		for i, it := range items {
			out[i] = it.text
		}
		return out
	}
	return []string{
		FormatPatrolLine("Ownerless to-dos", texts(ownerless)),
		FormatPatrolStarvingLine(status, oldestReady, firstSweepAt, now),
		FormatPatrolLine("Half-moved to-dos", texts(halfMoved)),
		FormatPatrolLine("Waiting over 7 days", texts(waiting)),
	}
}

// FormatPatrolStarvingLine names directions autopull leaves hungry: ready work, room under cap,
// oldest ready to-do older than PatrolStarvingAfter, and no wake (or first sweep) within that hour.
// When idle autopull is disabled or inactive (e.g., switched off, standby, or disallowed by supervision),
// no direction is listed.
func FormatPatrolStarvingLine(status *assistantwire.SelfCheckAutopullStatus, oldestReady map[string]time.Time, firstSweepAt, now time.Time) string {
	const label = "Starving directions"
	if status == nil || status.Unknown {
		return label + ": unknown"
	}
	if !status.Enabled || !status.Active {
		return label + ": 0"
	}
	var items []string
	for _, row := range status.Directions {
		if row.ReadyCount <= 0 || row.Active >= row.Cap {
			continue
		}
		if at := oldestReady[string(row.DirectionID)]; at.IsZero() || now.Sub(at) <= PatrolStarvingAfter {
			continue
		}
		since := row.LastWakeAt
		if since.IsZero() {
			since = firstSweepAt
		}
		if since.IsZero() || now.Sub(since) <= PatrolStarvingAfter {
			continue
		}
		name := cmp.Or(strings.TrimSpace(row.Name), "a direction")
		items = append(items, fmt.Sprintf("%s (%s)", patrolName(name), clipRunes(oneLine(string(row.LastOutcome)), PatrolNameRunes)))
	}
	return FormatPatrolLine(label, items)
}

// UnattendedItem is one handed-out task formatted into the daily unattended report.
type UnattendedItem struct {
	id     string
	title  string
	origin string
}

// NewUnattendedItem builds an UnattendedItem for FormatUnattendedReport.
func NewUnattendedItem(id, title, origin string) UnattendedItem {
	return UnattendedItem{id: id, title: title, origin: origin}
}

// FormatUnattendedReport renders the split daily unattended report: ownerless tasks first,
// then queued tasks, naming at most UnattendedListed tasks in total.
func FormatUnattendedReport(ownerless, queued []UnattendedItem) string {
	total := len(ownerless) + len(queued)
	if total == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Handed-out tasks nothing works on: %d. They are not counted for the owner; assign each to a supervisor, start it again, or close it:", total)
	left := UnattendedListed
	part := func(label string, list []UnattendedItem) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%d):", label, len(list))
		named := min(len(list), left)
		left -= named
		for _, t := range list[:named] {
			fmt.Fprintf(&b, "\n- %s %q (from %s)", t.id, clipRunes(oneLine(t.title), 61), t.origin)
		}
		if more := len(list) - named; more > 0 {
			fmt.Fprintf(&b, "\n- and %d more", more)
		}
	}
	part("Ownerless, nothing will pick these up", ownerless)
	part("Queued in a direction or with a supervisor", queued)
	return b.String()
}
