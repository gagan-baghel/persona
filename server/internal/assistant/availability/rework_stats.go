package availability

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Worker dispatch and rework statistics (#31963): the other side of Supervision — instead of what the *reviewer*
// model cost, these rows describe the *working* agent the task was dispatched to, its rework record and how often
// the rework-escalation ladder moved it.
//
// Two sources, both already recorded, with no new table and no new write path:
//
//   - model_routing rows: one per active candidate dispatch, carrying the collaboration tier and the model/effort
//     the start settled on, plus its instant (the dispatch count and the duration's start);
//   - task_reviewed work events: the worker snapshot (tier/worker_model/worker_effort) and the round's rework_kind
//     written at review time (availability_supervision.go), plus verdicts and rework rounds.
//
// rework_escalated events are counted too: the opt-in escalation ladder (#31963 part 2) emits them; the read already
// understands the kind so the statistics are stable when that writer lands.
//
// A model nobody can name is one "" row, exactly as ByModel does.

// ReworkEscalatedEvent marks one ladder step actually taken for a rework.
const ReworkEscalatedEvent = "rework_escalated"

// modelRoutingReader is the store's dispatch-history read (db.DB has it); asserted against the shared Store so the
// availability Host stays at its width.
type modelRoutingReader interface {
	ModelRoutings(ctx context.Context, profile string, since time.Time) ([]db.ModelRoutingRow, error)
}

// reworkStats is the tier x worker-model read. Unexported like supervisionStats: the read is serialized by the
// availability handler and named nowhere outside the component, so it adds no app-exported-record count.
type reworkStats struct {
	// ByTierModel: most dispatches first, then accepted, then tier/model/effort.
	ByTierModel []reworkTierModel `json:"by_tier_model"`
}

// reworkTierModel is one collaboration tier and worker model/effort cell.
type reworkTierModel struct {
	Tier   string `json:"tier"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Dispatches: active model_routing rows for the cell in the window (one per candidate start that linked).
	Dispatches int `json:"dispatches"`
	// Accepted: task_reviewed acceptances attributed to the worker cell that closed the task.
	Accepted int `json:"accepted"`
	// FirstPass: those accepted with zero rework rounds since the task's previous acceptance (or start).
	FirstPass int `json:"first_pass"`
	// FirstPassRate is FirstPass over Accepted; 0 when nothing was accepted.
	FirstPassRate float64 `json:"first_pass_rate"`
	// ReworkEvents: verdict="rework" reviews attributed to the worker cell that was sent back.
	ReworkEvents int `json:"rework_events"`
	// ReworkRounds: the rework-round counts carried by the acceptances in the cell (each acceptance reports the
	// rounds since its previous acceptance, so summing them never double counts).
	ReworkRounds int `json:"rework_rounds"`
	// AvgReworkRounds is ReworkRounds over Accepted.
	AvgReworkRounds float64 `json:"avg_rework_rounds"`
	// Escalations: rework_escalated steps whose from-cell is this tier/model/effort.
	Escalations int `json:"escalations"`
	// AvgDurationSeconds is the mean wall time from the task's first active dispatch inside the window to its
	// acceptance, attributed to the accepting worker cell. A task whose first dispatch is outside the window
	// contributes no duration: its start is not known from the rows here.
	AvgDurationSeconds float64 `json:"avg_duration_seconds"`
}

type reworkCellKey struct {
	tier   string
	model  string
	effort string
}

// SummarizeRework reads the tier x worker-model statistics out of routing rows and review events, oldest first.
func SummarizeRework(since time.Time, routings []db.ModelRoutingRow, events []db.WorkEvent) reworkStats {
	out := reworkStats{ByTierModel: []reworkTierModel{}}
	cells := map[reworkCellKey]*reworkTierModel{}
	firstDispatch := map[string]time.Time{} // todo -> its earliest active dispatch in the window
	durationSum := map[reworkCellKey]float64{}
	durationN := map[reworkCellKey]int{}

	cell := func(k reworkCellKey) *reworkTierModel {
		c := cells[k]
		if c == nil {
			c = &reworkTierModel{Tier: k.tier, Model: k.model, Effort: k.effort}
			cells[k] = c
		}
		return c
	}
	str := func(e db.WorkEvent, k string) string { v, _ := e.Detail[k].(string); return v }
	num := func(e db.WorkEvent, k string) (float64, bool) {
		switch v := e.Detail[k].(type) {
		case float64:
			return v, true
		case int:
			return float64(v), true
		}
		return 0, false
	}

	// Dispatches and the duration start come from the authoritative routing rows. Rows without a to-do are a
	// conversation's own model routing, not a task dispatch, and stay out of the task statistics.
	for _, r := range routings {
		if !r.Active || r.TodoID == "" || r.At.Before(since) {
			continue
		}
		k := reworkCellKey{r.Tier, r.Model, r.Effort}
		cell(k).Dispatches++
		if first, ok := firstDispatch[r.TodoID]; !ok || r.At.Before(first) {
			firstDispatch[r.TodoID] = r.At
		}
	}

	for _, e := range events {
		if e.At.Before(since) {
			continue
		}
		switch e.Kind {
		case TaskReviewedEvent:
			todo := str(e, "todo")
			k := reworkCellKey{str(e, "tier"), str(e, "worker_model"), str(e, "worker_effort")}
			c := cell(k)
			if str(e, "verdict") != reviewAccepted {
				if str(e, "verdict") == reviewRework {
					c.ReworkEvents++
				}
				continue
			}
			c.Accepted++
			rounds, _ := num(e, "rework_rounds")
			c.ReworkRounds += int(rounds)
			if rounds == 0 {
				c.FirstPass++
			}
			if first, ok := firstDispatch[todo]; ok && !e.At.Before(first) {
				if secs := e.At.Sub(first).Seconds(); secs >= 0 {
					durationSum[k] += secs
					durationN[k]++
				}
			}
		case ReworkEscalatedEvent:
			// Count on the cell the rework moved away from; fall back to the event's own worker keys.
			k := reworkCellKey{str(e, "tier"), str(e, "from_model"), str(e, "from_effort")}
			if k.model == "" {
				k.model = str(e, "worker_model")
			}
			if k.effort == "" {
				k.effort = str(e, "worker_effort")
			}
			cell(k).Escalations++
		}
	}

	for k, c := range cells {
		if c.Accepted > 0 {
			c.FirstPassRate = float64(c.FirstPass) / float64(c.Accepted)
			c.AvgReworkRounds = float64(c.ReworkRounds) / float64(c.Accepted)
		}
		if n := durationN[k]; n > 0 {
			c.AvgDurationSeconds = durationSum[k] / float64(n)
		}
		out.ByTierModel = append(out.ByTierModel, *c)
	}
	slices.SortFunc(out.ByTierModel, func(a, b reworkTierModel) int {
		return cmp.Or(cmp.Compare(b.Dispatches, a.Dispatches), cmp.Compare(b.Accepted, a.Accepted),
			cmp.Compare(a.Tier, b.Tier), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Effort, b.Effort))
	})
	return out
}
