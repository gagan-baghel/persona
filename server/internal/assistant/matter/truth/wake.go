package truth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	Unattended = "matter_unattended"
	Escalated  = "matter_escalated"
)

type WakeReader interface {
	MatterWakeCount(context.Context, string, string, time.Time) (int, error)
}

type WakeDetailsReader interface {
	MatterWakeDetails(context.Context, string, string, time.Time) ([]db.MatterWakeRow, error)
}

// WakeOptions is the contract-shaped rendering view.
type WakeOptions = assistantwire.MatterWakeOptions

// WakeEntry discards stale notices after a recovery or reassignment. The
// signal itself still carries no source identifiers for a main escalation;
// the facts are read again when the entry is rendered and never trusted from
// the queued signal.
func WakeEntry(ctx context.Context, st WakeReader, id, kind, key, to, main, language string, opts ...WakeOptions) (prompts.SuperviseEntry, bool, bool) {
	var empty prompts.SuperviseEntry
	var view WakeOptions
	if len(opts) > 0 {
		view = opts[0]
	}
	at, err := time.Parse(time.RFC3339Nano, key)
	if err != nil || to == "" || kind == Escalated && (id != "" || to != main) || kind == Unattended && id == "" {
		return empty, false, false
	}
	if st == nil {
		return empty, false, true
	}
	count, err := st.MatterWakeCount(ctx, id, to, at)
	if err != nil || count == 0 {
		return empty, false, err != nil
	}
	details, ok := st.(WakeDetailsReader)
	if !ok {
		return empty, false, true
	}
	rows, err := details.MatterWakeDetails(ctx, id, to, at)
	if err != nil {
		return empty, false, true
	}
	if len(rows) == 0 {
		return empty, false, false
	}
	escalated := kind == Escalated
	e := prompts.SuperviseEntry{Kind: kind, Detail: prompts.RenderMatterWake(language, count, escalated)}
	var lines []string
	var first *db.MatterWakeRow
	privateFirst := false
	for i := range rows {
		row := rows[i]
		private := view.Route != nil && to != row.Supervisor && func() bool { _, _, p, _ := view.Route(ctx, row.Supervisor); return p }()
		if private {
			lines = append(lines, "- private space matter; contact its supervisor there")
			if first == nil {
				privateFirst = true
			}
			continue
		}
		if first == nil {
			first = &rows[i]
		}
		lines = append(lines, formatWakeRow(row, view))
	}
	if first == nil {
		e.Title = "Private space matter"
	} else {
		e.Title = clipWakeText(first.Title, 160)
		if !escalated {
			e.ID = first.ID
			e.Minutes = first.Minutes
			e.DoneWhen = first.DoneWhen
			e.Link = deeplink.Web(view.Web, deeplink.Todo(first.ID))
		}
	}
	if first == nil && !privateFirst {
		e.Title = "Unattended matter"
	}
	e.Detail = strings.TrimSpace(e.Detail + "\n" + strings.Join(lines, "\n"))
	return e, true, false
}

func formatWakeRow(row db.MatterWakeRow, view WakeOptions) string {
	supervisor := row.Supervisor
	if view.Name != nil {
		if name := strings.TrimSpace(view.Name(row.Supervisor)); name != "" {
			if name == row.Supervisor {
				supervisor = name
			} else {
				supervisor = name + " (" + row.Supervisor + ")"
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- title=%q; supervisor=%s", clipWakeText(row.Title, 160), supervisor)
	if link := deeplink.Web(view.Web, deeplink.Conversation(row.Supervisor)); link != "" {
		fmt.Fprintf(&b, "; supervisor_link=%s", link)
	}
	fmt.Fprintf(&b, "; stalled=%d minutes", max(0, row.Minutes))
	fmt.Fprintf(&b, "; acceptance=%q", wakeCriteria(row.DoneWhen))
	if link := deeplink.Web(view.Web, deeplink.Todo(row.ID)); link != "" {
		fmt.Fprintf(&b, "; task_link=%s", link)
	} else {
		fmt.Fprintf(&b, "; task_id=%s", row.ID)
	}
	return b.String()
}

func wakeCriteria(criteria []string) string {
	var parts []string
	extra := 0
	for _, criterion := range criteria {
		criterion = strings.Join(strings.Fields(criterion), " ")
		if criterion == "" {
			continue
		}
		if len(parts) == 3 {
			extra++
			continue
		}
		parts = append(parts, clipWakeText(criterion, 240))
	}
	if len(parts) == 0 {
		return "not recorded"
	}
	out := strings.Join(parts, " | ")
	if extra > 0 {
		out += fmt.Sprintf(" | +%d more", extra)
	}
	return clipWakeText(out, 760)
}

func clipWakeText(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "..."
}
