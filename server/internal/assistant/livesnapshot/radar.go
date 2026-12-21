package livesnapshot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

type HealthReader interface {
	MatterHealth(context.Context, time.Time) ([]db.MatterHealthRow, error)
}

type health struct{ matters, violations, jobs, ok, alerts int }

func (h health) suffix() string {
	if h.jobs+h.matters == 0 {
		return ""
	}
	return fmt.Sprintf(" matters=%d(violations=%d) jobs=%d(ok=%d/alert=%d)", h.matters, h.violations, h.jobs, h.ok, h.alerts)
}

func visibleOwner(hidden map[string]bool, o prompts.SnapshotOwner) bool {
	return !hidden[o.Origin] && !hidden[o.Supervisor]
}

// ReadHealth runs with the snapshot deadline, outside the message path.
func ReadHealth(ctx context.Context, st HealthReader, now time.Time) []prompts.MatterObservation {
	if st == nil {
		return nil
	}
	rows, err := st.MatterHealth(ctx, now.Add(-30*time.Minute))
	if err != nil {
		return nil
	}
	out := make([]prompts.MatterObservation, len(rows))
	for i, row := range rows {
		out[i] = prompts.MatterObservation(row)
	}
	return out
}

// AddRadar enriches the existing rows without adding another directory.
// Apply the current policy even to cached rows. Unknown owners are private.
func AddRadar(snap *prompts.Snapshot, c *prompts.AssistantContext, main string, hidden map[string]bool, now time.Time) string {
	if !c.Main || snap == nil || snap.MatterHealth == nil {
		return ""
	}
	public := map[string]bool{main: true}
	for _, d := range c.Directions {
		public[d.ID] = true
	}
	for _, s := range c.SpaceSupervisors {
		if s.ID != "" {
			public[string(s.ID)] = true
		}
	}
	r := prompts.MatterRadar{Language: c.Language}
	byOwner := map[string]health{}
	for _, row := range snap.MatterHealth {
		private := hidden == nil || !public[row.Owner] || hidden[row.Destination] || row.Destination != "" && !public[row.Destination] || !visibleOwner(hidden, prompts.SnapshotOwner{Supervisor: row.Owner, Origin: row.Origin})
		h := byOwner[row.Owner]
		alert := row.State != "ok"
		switch row.Kind {
		case "matter":
			r.Matters++
			h.matters++
			if alert {
				r.Violations++
				h.violations++
				if private {
					r.PrivateViolations++
				}
			}
		case "handoff":
			r.Overdue++
			if private {
				r.PrivateOverdue++
			}
		case "job":
			r.Jobs++
			h.jobs++
			if row.State == "unknown" || row.State == "unavailable" {
				alert = false
			}
			if row.State == "ok" {
				h.ok++
			}
			if alert {
				r.Alerts++
				h.alerts++
				if private {
					r.PrivateAlerts++
				}
			}
		default:
			continue
		}
		if private {
			continue
		}
		byOwner[row.Owner] = h
		if alert && len(r.Items) < 12 {
			item := prompts.MatterAlert{Kind: row.Kind, ID: row.ID, Title: radarTitle(row.Title), Owner: row.Owner, State: row.State, Reason: row.Reason, Minutes: max(0, int(now.Sub(row.Since).Minutes()))}
			if row.Kind == "handoff" {
				item.Destination = row.Destination
			}
			r.Items = append(r.Items, item)
		}
	}
	if !c.Direct {
		for i, d := range c.Directions {
			c.Directions[i].Name += byOwner[d.ID].suffix()
		}
		for i, s := range c.SpaceSupervisors {
			c.SpaceSupervisors[i].Name += byOwner[string(s.ID)].suffix()
		}
	}
	return prompts.RenderMatterRadar(r, c.Direct)
}

// Directions keeps the authoritative space row when both directories list a seat.
func Directions(c *prompts.AssistantContext, ids []string, names map[string]string, main string, hidden map[string]bool) {
	if hidden == nil {
		return
	}
	seen := map[string]bool{"": true, main: true}
	for _, seat := range c.SpaceSupervisors {
		seen[string(seat.ID)] = true
	}
	for _, id := range ids {
		if !seen[id] && !hidden[id] {
			seen[id] = true
			c.Directions = append(c.Directions, prompts.ContextDirection{ID: id, Name: names[id]})
		}
	}
}

func radarTitle(raw string) string {
	title := []rune(strings.Join(strings.Fields(raw), " "))
	return string(title[:min(60, len(title))])
}
