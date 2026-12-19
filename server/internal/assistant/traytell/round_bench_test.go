package traytell

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// benchRow is one list row as GET /api/v1/todos writes it: the fields the tray reads and some it skips.
type benchRow struct {
	assistantwire.TrayTodo
	Notes string         `json:"notes"`
	View  map[string]any `json:"view"`
}

// benchList is n list rows, nearly all finished long ago, each naming a plan of its own, with the plans' JSON as the
// manager's loader answers it: the scale of #34657 (about 90 open and 5,200 closed to-dos).
func benchList(n int, round int) ([]byte, []byte) {
	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	rows := make([]benchRow, n)
	plans := make(map[string]assistantwire.TrayPlan, n)
	for i := range rows {
		id, plan := wireids.TodoID(fmt.Sprintf("todo_%06d", i)), fmt.Sprintf("plan_%06d", i)
		at := base.Add(time.Duration(i) * time.Minute)
		row := assistantwire.TrayTodo{ID: id, Title: fmt.Sprintf("fix the login crash %d", i), Origin: fmt.Sprintf("chat_%d", i%40),
			PlanID: assistantwire.TrayPlanID(plan), CreatedAt: at, UpdatedAt: at, PrerequisiteBlockers: []string{},
			Agents:      []assistantwire.TrayAgent{{MachineID: "box", SessionID: wireids.SessionID(fmt.Sprintf("s%06d", i))}},
			Supervision: &assistantwire.TraySupervision{Supervisor: fmt.Sprintf("chat_%d", i%40), State: "accepted", UpdatedAt: at},
			Check:       &assistantwire.TrayCheck{Verdict: "done"}, PRURL: fmt.Sprintf("https://example.com/o/r/pull/%d", i)}
		if i >= 90 {
			row.DoneAt = at.Add(40 * time.Minute)
		}
		if i == 0 {
			row.Title = fmt.Sprintf("fix the login crash, round %d", round)
		}
		rows[i] = benchRow{TrayTodo: row, Notes: "the login page crashes in landscape",
			View: map[string]any{"phase": "done", "section": "done", "line": map[string]any{"text": "merged and covered by a UI test"}}}
		plans[plan] = assistantwire.TrayPlan{ID: assistantwire.TrayPlanID(plan), Conversation: row.Origin, State: "started", CreatedAt: at,
			Tasks: []assistantwire.TrayPlanTask{{TodoID: id}, {}}}
	}
	rawRows, _ := json.Marshal(rows)
	rawPlans, _ := json.Marshal(plans)
	return rawRows, rawPlans
}

// BenchmarkRoundNewList: a live round under a new to-do list generation, which reads the list rows and the plans
// again (#34657, item 1). same: nothing changed since the round before; one: one row's title changed.
func BenchmarkRoundNewList(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		for _, change := range []string{"same", "one"} {
			b.Run(fmt.Sprintf("todos=%d/%s", n, change), func(b *testing.B) {
				lists := [2][]byte{}
				lists[0], _ = benchList(n, 0)
				lists[1], _ = benchList(n, 1)
				_, plans := benchList(n, 0)
				in := assistantwire.TrayInput{Main: "chat_0", Now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
				var tl Teller
				gen := uint64(1)
				load := func([]string) []byte { return plans }
				tl.Round(gen, func() []byte { return lists[0] }, load, in, nil, time.UTC)
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					gen++
					rows := lists[0]
					if change == "one" {
						rows = lists[i%2]
					}
					tl.Round(gen, func() []byte { return rows }, load, in, nil, time.UTC)
				}
			})
		}
	}
}
