//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/scheduledrun"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestReviewAdvisesOnUntrackedNextSteps(t *testing.T) {
	const shadow = "Run the read-only shadow"
	const batches = "Schedule the remaining batches"
	for _, tc := range []struct {
		name, reply, field, text, disposition, want, absent string
	}{
		{name: "note", field: "note", text: "Next step: " + shadow, want: shadow},
		{name: "inline agent recommendation", reply: "**结论有条件通过。** 建议先跑只读影子。", want: "先跑只读影子"}, // i18n-ignore: captured report form
		{name: "reason", field: "reason", text: "建议下一步：" + batches, want: batches},             // i18n-ignore: captured report wording
		{name: "agent final with unrelated follow-up", reply: "## Suggested next steps\n- " + shadow + "\n- " + batches, disposition: "link", want: batches, absent: shadow},
		{name: "closed follow-up", field: "note", text: "Next step: " + shadow, disposition: "closed", want: shadow},
		{name: "explicit decline", reply: "Next step: " + shadow, field: "note", text: "No follow-up: " + shadow, absent: "Follow-up needed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := "The report is ready.\n\n" + tc.reply
			s, f, todo := guardedReviewTask(t, answer)
			f.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: answer})
			fields := map[string]any{"verdict": reviewAccepted, "user_check": true, "checks": metChecks()}
			if tc.field != "" {
				fields[tc.field] = tc.text
			}
			switch tc.disposition {
			case "link":
				followUp := createRequestAndPiece(t, s, "conv1", shadow, "", todo.ID, nil)
				fields["deferred_scope"], fields["follow_up_todo_id"] = shadow, followUp.ID
			case "closed":
				followUp := createRequestAndPiece(t, s, "conv1", shadow, "", todo.ID, nil)
				done := true
				if _, err := s.editTodo(t.Context(), followUp.ID, db.TodoEdit{Done: &done}); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.runTool(t.Context(), "server", "conv1", "task_review", reviewRaw(t, todo.ID, fields))
			if err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (!strings.Contains(got, "Follow-up needed") || !strings.Contains(got, tc.want)) {
				t.Fatalf("acceptance missed untracked next step %q: %s", tc.want, got)
			}
			if tc.absent != "" && strings.Contains(got, tc.absent) {
				t.Fatalf("recorded disposition was flagged: %s", got)
			}
			if cur := todoNow(s, todo.ID); cur.DoneAt != nil || cur.Supervision.State != reviewUserCheck {
				t.Fatalf("acceptance should await owner verification: %+v", cur)
			}
		})
	}
}

func TestScheduledDirectionListsUnassignedToDos(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	const lead = "lead"
	f.known[lead] = true
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID, v.Leaders = "main", "server", []string{lead, "other"} })
	initBriefFallbackState(s)
	now := time.Now()
	s.todos.mu.Lock()
	for _, item := range []Todo{
		{ID: "todo_shadow", Title: "Run a read-only shadow", DirectionID: lead},
		{ID: "todo_inherited", Title: "Check the results", PartOf: "todo_shadow"},
		{ID: "todo_other", Title: "Other direction", DirectionID: "other"},
		{ID: "todo_due", Title: "Scheduled time", DirectionID: lead, DueAt: &now},
		{ID: "todo_dueday", Title: "Scheduled date", DirectionID: lead, DueDate: "2027-01-10"},
		{ID: "todo_done", Title: "Closed work", DirectionID: lead, DoneAt: &now},
		{ID: "todo_agent", Title: "Assigned work", DirectionID: lead, Agents: []TodoAgent{{SessionID: "agent"}}},
		{ID: "todo_someday", Title: "Work set aside", DirectionID: lead, SomedayUntil: &now},
	} {
		s.todos.todos[item.ID] = &item
	}
	s.todos.mu.Unlock()
	task := schedule.Task{ID: "direction-check", Title: "Patrol", Prompt: "Check the milestone list.", Repeat: schedule.RepeatInterval,
		EveryMinutes: 30, Enabled: true, SessionID: lead, MachineID: "server"}
	setTasks(s, task)
	run, err := s.schedule().RunTask(task, now, now, true, false)
	if err != nil || run.SessionID != lead {
		t.Fatalf("send to direction: %+v %v", run, err)
	}
	text := f.lastSend(t)["text"].(string)
	if !scheduledrun.RunAsk(text, task.Prompt) {
		t.Fatalf("scheduled input no longer matches its run: %q", text)
	}
	for _, want := range []string{"Run a read-only shadow (todo_shadow)", "Check the results (todo_inherited)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("direction check-in missed %q: %s", want, text)
		}
	}
	for _, absent := range []string{"todo_other", "todo_due", "todo_dueday", "todo_done", "todo_agent", "todo_someday"} {
		if strings.Contains(text, absent) {
			t.Fatalf("direction check-in included %s: %s", absent, text)
		}
	}
}

func TestDailyBriefingListsAgedIrreversibleDecisionsInMain(t *testing.T) {
	needsBriefingModule(t)
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main", "server" })
	initBriefFallbackState(s)
	now := time.Now()
	cases := []struct {
		id, title, why    string
		age               time.Duration
		recheck, answered bool
	}{
		{"todo_aged", "Apply schema migration", whyIrreversible, decisionRecheckAfter + time.Hour, true, false},
		{"todo_fresh", "Fresh owner decision", whyIrreversible, time.Hour, false, false},
		{"todo_safe", "Reversible default", whyOnlyOwnerKnow, decisionRecheckAfter + time.Hour, false, false},
		{"todo_answered", "Already answered", whyIrreversible, decisionRecheckAfter + time.Hour, false, true},
	}
	s.todos.mu.Lock()
	s.accept.mu.Lock()
	for _, c := range cases {
		at := now.Add(-c.age)
		ask := &acceptAsk{AskedAt: at, WhyOwner: c.why, Reason: c.title + "?", Recommend: "Approve", Conclusion: true, Outcome: outcomeDecide}
		review := TaskReview{At: at, Verdict: reviewNeedsUser}
		if c.recheck {
			ask.RecheckAt, review.RecheckAt = at.Add(decisionRecheckAfter), at.Add(decisionRecheckAfter)
		}
		if c.answered {
			ask.AcceptedAt = at.Add(time.Hour)
		}
		s.todos.todos[c.id] = &Todo{ID: c.id, Title: c.title, Origin: "lead",
			Supervision: &Supervision{State: reviewNeedsUser, Supervisor: "lead", Reviews: []TaskReview{review}}}
		s.accept.asks[c.id] = ask
	}
	s.accept.mu.Unlock()
	s.todos.mu.Unlock()

	task := schedule.Task{ID: "morning", Title: "Morning briefing", Prompt: "Summarize today's work.", Repeat: schedule.RepeatDaily,
		Time: "09:00", Enabled: true, Facts: true, MachineID: "server"}
	setTasks(s, task)
	run, err := s.schedule().RunTask(task, now, now, true, false)
	if err != nil || run.SessionID == "" || run.SessionID == "main" {
		t.Fatalf("run the briefing in its own conversation: %+v %v", run, err)
	}
	prompt := f.lastSend(t)["text"].(string)
	if !strings.Contains(prompt, "Apply schema migration?") {
		t.Fatalf("daily briefing prompt missed returned decision: %s", prompt)
	}
	items, err := s.feedItems(t.Context(), "main", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, item := range items {
		if item.Kind == feedNotice && strings.HasPrefix(item.ID, "feed_aged_decisions_") {
			var notice noticeBody
			if err := json.Unmarshal(item.Body, &notice); err != nil {
				t.Fatal(err)
			}
			text = notice.Text
		}
	}
	if !strings.Contains(text, "Apply schema migration?") || !strings.Contains(text, i18n.T(s.lang(t.Context()), "assistant-reports.aged_decisions_brief")) {
		t.Fatalf("main conversation missed daily decision brief or alternative-work guidance: %q", text)
	}
	for _, c := range cases[1:] {
		if strings.Contains(text, c.title) {
			t.Fatalf("decision brief included an ineligible card: %s", text)
		}
	}
	if ask, ok := s.askCopy("todo_aged"); !ok || !ask.AcceptedAt.IsZero() || ask.RecheckAt.IsZero() {
		t.Fatalf("briefing changed the retained decision: %+v", ask)
	}
}
