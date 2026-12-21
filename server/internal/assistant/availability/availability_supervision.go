package availability

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
)

// What supervision costs per accepted task (#5086, step K1 of docs/design/proposals/main-chat-availability.md;
// docs/assistant/assistant.md "Supervision by model"): per model and effort the reviewing conversation ran on, how
// many tasks it accepted, how many of those were reopened within a day and how many rework rounds they took; and per
// day and supervisor conversation, the tasks it accepted next to the output tokens it generated. Work events like the
// rest of availability.go, no new table: one per task_review, and the round event's own model, effort and output
// count.
//
// The tokens are not attributed to tasks: nothing recorded says which task a supervisor's turn was spent on (a
// supervision message gathers several tasks' signals, the token counts are per conversation or per machine), so the
// read puts a conversation's day of output next to that day's acceptances and leaves the division to the reader.
const (
	// TaskReviewedEvent: a conversation or a task leader's agent gave a task_review. Detail: todo, verdict (as
	// written: a rework past its rounds is needs_user), round (the task's rework rounds so far in all, as its ledger
	// counts them), rework_rounds (those since the task was last accepted: what this acceptance took), conversation
	// (the reviewer), role (the supervisor* constants), model and effort (what the reviewer ran on, SupervisorRuns;
	// absent when not known). An acceptance is recorded once it closed the task: not of a task that was closed
	// already, nor when the close failed or closed nothing (a concern).
	TaskReviewedEvent = "task_reviewed"
)

// SupervisionReopenWithin: a reopen this soon after an acceptance counts against it, and an acceptance younger than
// this is not settled yet. The work stats' wrong_done uses the same day for the judge's closes (wrongDoneWithin,
// agents_work_wrong_done.go).
const SupervisionReopenWithin = 24 * time.Hour

// Which supervisor a reviewing conversation is.
const (
	SupervisorMain       = "main"
	SupervisorBackground = "background"
	SupervisorLeader     = "leader"
	SupervisorOther      = "conversation" // a side conversation reviewing what it handed out
	SupervisorTaskLeader = "task_leader"  // a task leader's agent reviewing its workers (task_leader.go)
)

// supervisorRole is which supervisor conversation id is.
func (c *Component) supervisorRole(ctx context.Context, id string) string {
	switch {
	case c.host.IsMain(ctx, id):
		return SupervisorMain
	case c.host.IsBackground(ctx, id):
		return SupervisorBackground
	case c.host.IsLeader(ctx, id):
		return SupervisorLeader
	}
	return SupervisorOther
}

// SupervisorRuns is the model and effort conversation id (of role) runs on: what its node lists for it, else, for the
// main conversation and the background supervisor, what their purpose is set to. Either may be "" (the launcher's
// own default, which nothing here can name).
func (s *Component) SupervisorRuns(ctx context.Context, id, role string) (model, effort string) {
	if c, ok := s.host.NodeSession(s.host.ConversationMachine(ctx, id), id); ok {
		model, effort = c.Model, c.Effort
	}
	if model != "" && effort != "" {
		return model, effort
	}
	purpose := ""
	switch role {
	case SupervisorMain:
		purpose = "assistant"
	case SupervisorBackground:
		purpose = models.PurposeSupervise
	}
	if purpose != "" {
		if b, err := s.host.Models().ResolveModel(ctx, purpose); err == nil {
			model, effort = cmp.Or(model, b.Model), cmp.Or(effort, b.Effort)
		}
	}
	return model, effort
}

// TaskReviewed records conversation self's review of task todo: verdict as written, round the task's rework rounds
// so far in all and rework those since it was last accepted. kind is the round's rework_kind (empty off a verdict
// that is not a rework), and the working agent's tier/model/effort are read from the task's latest dispatch.
func (c *Component) TaskReviewed(ctx context.Context, self, todo, verdict string, round, rework int, kind string) {
	role := c.supervisorRole(ctx, self)
	model, effort := c.SupervisorRuns(ctx, self, role)
	c.reviewRecorded(ctx, todo, verdict, round, rework, kind, self, role, model, effort)
}

// LeaderTaskReviewed records the review a task leader's agent (machine's session) gave its worker task todo, by what
// the agent's node lists it running on.
func (s *Component) LeaderTaskReviewed(ctx context.Context, machine, session, todo, verdict string, round, rework int, kind string) {
	var model, effort string
	if c, ok := s.host.NodeSession(machine, session); ok {
		model, effort = c.Model, c.Effort
	}
	s.reviewRecorded(ctx, todo, verdict, round, rework, kind, session, SupervisorTaskLeader, model, effort)
}

// latestRoutingReader is the store's read of a to-do's newest active dispatch (db.ModelRouting has it); asserted
// against the shared Store so the availability Host stays unchanged.
type latestRoutingReader interface {
	LatestModelRouting(ctx context.Context, todoID string) (*db.ModelRoutingRow, error)
}

// workerDispatch names the working agent the task's latest active dispatch settled on, for the per-model rework
// statistics (#31963). Unknown while there is no database, no row or the read fails: the event omits the keys rather
// than inventing a model.
func (c *Component) workerDispatch(ctx context.Context, todo string) (tier, model, effort string) {
	st := c.host.Store()
	if st == nil || todo == "" {
		return "", "", ""
	}
	reader, ok := st.(latestRoutingReader)
	if !ok {
		return "", "", ""
	}
	// A review must not wait on the stats read: bound it like the other background record writes.
	read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	row, err := reader.LatestModelRouting(read, todo)
	if err != nil || row == nil {
		return "", "", ""
	}
	return row.Tier, row.Model, row.Effort
}

func (c *Component) reviewRecorded(ctx context.Context, todo, verdict string, round, rework int, kind, reviewer, role, model, effort string) {
	detail := map[string]any{"todo": todo, "verdict": verdict, "round": round, "rework_rounds": rework,
		"conversation": reviewer, "role": role}
	if model != "" {
		detail["model"] = model
	}
	if effort != "" {
		detail["effort"] = effort
	}
	// The worker the review judges, distinct from the reviewer above. Snapshot the latest dispatch at review time:
	// the rework ladder's next candidate is started only after this event, so this is the round that was reviewed.
	if tier, wmodel, weffort := c.workerDispatch(ctx, todo); tier != "" || wmodel != "" || weffort != "" {
		detail["tier"] = tier
		if wmodel != "" {
			detail["worker_model"] = wmodel
		}
		if weffort != "" {
			detail["worker_effort"] = weffort
		}
	}
	// A rework past its cap is rewritten to needs_user before this point; the kind belongs to the rework verdict
	// only (readTaskReviewArgs enforces the same on input).
	if kind != "" && verdict == reviewRework {
		detail["rework_kind"] = kind
	}
	c.host.WorkEvent("", "", TaskReviewedEvent, detail)
}

// RoundRan adds to a round event's detail what machine's conversation session ran on as the round ended, as its node
// lists it: model, effort, and output_tokens, the output it has generated so far in all (Session.OutputTokensValue; the
// read takes the difference between two rounds). Each is left out while not known.
func (s *Component) RoundRan(machine, session string, detail map[string]any) map[string]any {
	c, ok := s.host.NodeSession(machine, session)
	if !ok {
		return detail
	}
	if c.Model != "" {
		detail["model"] = c.Model
	}
	if c.Effort != "" {
		detail["effort"] = c.Effort
	}
	if c.OutputTokensValue() > 0 {
		detail["output_tokens"] = int(c.OutputTokensValue())
	}
	return detail
}

// supervisionStats is the availability read's supervision.
type supervisionStats struct {
	// ByModel: per model and effort the reviewing conversation ran on, most acceptances first.
	ByModel []supervisorModel `json:"by_model"`
	// Days: per day (the owner's time zone) and conversation that reviewed a task in the window; newest day first.
	Days []supervisorDay `json:"days"`
}

type supervisorModel struct {
	// Model and Effort: what the reviewer ran on when it accepted; "" when not known (the launcher's own default).
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Accepted: the acceptances in the window: a task_review that accepted a task and closed it. A task accepted,
	// reopened and accepted again is two.
	Accepted int `json:"accepted"`
	// Settled: those of them made at least SupervisionReopenWithin before the read, whose day to be reopened in is
	// over. Reopened: the settled ones whose task was reopened within SupervisionReopenWithin of the acceptance,
	// whichever way. Reopened over Settled is the same rule for every row, however long ago its model was in use.
	Settled  int `json:"settled"`
	Reopened int `json:"reopened"`
	// ReworkRounds: the times the accepted tasks were sent back between their previous acceptance (or their start)
	// and this one, whoever sent them back; ReworkRoundsPerTask is that over Accepted.
	ReworkRounds        int     `json:"rework_rounds"`
	ReworkRoundsPerTask float64 `json:"rework_rounds_per_task"`
}

type supervisorDay struct {
	Day          string `json:"day"`
	Conversation string `json:"conversation"`
	// Role: main, background, leader or conversation (a side conversation reviewing what it handed out). A task
	// leader's agent has no day: its rounds are not an assistant conversation's, so there is no output to put here.
	Role string `json:"role"`
	// Model and Effort: what the conversation ran on at the day's last round, else at its last review; "" when not
	// known.
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Accepted: the tasks the conversation accepted that day.
	Accepted int `json:"accepted"`
	// OutputTokens: the output tokens the conversation generated in the rounds that ended that day, all of them: its
	// talk with the owner too, and no input or cached tokens. Not a cost of the day's accepted tasks alone.
	OutputTokens int `json:"output_tokens"`
}

// SummarizeSupervision reads supervisionStats out of events (oldest first; those before since only give a
// conversation's output count to take the window's first difference from, and are otherwise not counted). now is the
// time of the read: an acceptance is settled SupervisionReopenWithin before it.
func SummarizeSupervision(since, now time.Time, events []db.WorkEvent, loc *time.Location) supervisionStats {
	out := supervisionStats{ByModel: []supervisorModel{}, Days: []supervisorDay{}}
	type accepted struct {
		at       time.Time
		key      [2]string // model, effort
		settled  bool
		reopened bool
	}
	models := map[[2]string]*supervisorModel{}
	byTodo := map[string][]*accepted{}
	days := map[[2]string]*supervisorDay{} // day, conversation
	roles := map[string]string{}           // the conversations that reviewed in the window → their role at the last review
	lastOut := map[[2]string]float64{}     // machine, session → the output count at its last round
	day := func(e db.WorkEvent, conversation string) *supervisorDay {
		k := [2]string{e.At.In(loc).Format(time.DateOnly), conversation}
		d := days[k]
		if d == nil {
			d = &supervisorDay{Day: k[0], Conversation: conversation}
			days[k] = d
		}
		return d
	}
	for _, e := range events {
		str := func(k string) string { v, _ := e.Detail[k].(string); return v }
		num := func(k string) (float64, bool) {
			switch v := e.Detail[k].(type) {
			case float64:
				return v, true
			case int: // as recorded, before the store's JSON
				return float64(v), true
			}
			return 0, false
		}
		switch e.Kind {
		case RoundEvent:
			total, ok := num("output_tokens")
			k := [2]string{e.MachineID, e.SessionID}
			prev, seen := lastOut[k]
			if ok {
				lastOut[k] = total
			}
			if e.At.Before(since) {
				continue
			}
			d := day(e, e.SessionID)
			if m, f := str("model"), str("effort"); m != "" || f != "" {
				d.Model, d.Effort = m, f
			}
			switch {
			case !ok || !seen: // no count, or nothing to take the difference from: the first recorded round counts nothing
			case total >= prev:
				d.OutputTokens += int(total - prev)
			default: // a new transcript: it counts from zero again
				d.OutputTokens += int(total)
			}
		case TaskReviewedEvent:
			if e.At.Before(since) {
				continue
			}
			isAccepted := str("verdict") == reviewAccepted
			if role := str("role"); role != SupervisorTaskLeader { // an agent: by_model only
				conversation := str("conversation")
				roles[conversation] = role
				d := day(e, conversation)
				if d.Model == "" && d.Effort == "" {
					d.Model, d.Effort = str("model"), str("effort")
				}
				if isAccepted {
					d.Accepted++
				}
			}
			if !isAccepted {
				continue
			}
			k := [2]string{str("model"), str("effort")}
			m := models[k]
			if m == nil {
				m = &supervisorModel{Model: k[0], Effort: k[1]}
				models[k] = m
			}
			m.Accepted++
			rounds, _ := num("rework_rounds")
			m.ReworkRounds += int(rounds)
			a := &accepted{at: e.At, key: k, settled: !now.Before(e.At.Add(SupervisionReopenWithin))}
			if a.settled {
				m.Settled++
			}
			byTodo[str("todo")] = append(byTodo[str("todo")], a)
		case todoReopenedEvent:
			// The acceptance it undoes: the task's latest one before it, once, when it is settled and the reopen came
			// within its day.
			list := byTodo[str("todo")]
			if n := len(list); n > 0 && list[n-1].settled && !list[n-1].reopened && !e.At.Before(list[n-1].at) &&
				e.At.Before(list[n-1].at.Add(SupervisionReopenWithin)) {
				list[n-1].reopened = true
				models[list[n-1].key].Reopened++
			}
		}
	}
	for _, m := range models {
		m.ReworkRoundsPerTask = float64(m.ReworkRounds) / float64(m.Accepted)
		out.ByModel = append(out.ByModel, *m)
	}
	slices.SortFunc(out.ByModel, func(a, b supervisorModel) int {
		return cmp.Or(cmp.Compare(b.Accepted, a.Accepted), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Effort, b.Effort))
	})
	for _, d := range days {
		if _, reviewed := roles[d.Conversation]; !reviewed || d.Accepted == 0 && d.OutputTokens == 0 {
			continue // not a supervisor in the window, or a day with nothing to put side by side
		}
		out.Days = append(out.Days, *d)
	}
	for i := range out.Days { // a day it only ran rounds on has the role of its reviews
		out.Days[i].Role = roles[out.Days[i].Conversation]
	}
	slices.SortFunc(out.Days, func(a, b supervisorDay) int {
		return cmp.Or(cmp.Compare(b.Day, a.Day), cmp.Compare(a.Conversation, b.Conversation))
	})
	return out
}
