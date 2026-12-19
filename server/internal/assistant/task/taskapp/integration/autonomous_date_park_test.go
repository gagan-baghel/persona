package integration_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/parkconsent"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// A supervisor's own date postponement (next_actor "internal") becomes a needs_user consent card (#24561). Under
// orchestration_policy=autonomous a trusted supervisor's postponement of a task it supervises parks directly, with no
// card, unless it passes the task's committed deadline, is more than 72 hours away, or is the third in a row. Guided
// keeps the card exactly as before.

type dateParkTodo struct {
	id, supervisor string
	due            *time.Time
	unsupervised   bool // no supervision record
}

func newDateParkService(t *testing.T, policy string, todos ...dateParkTodo) *assistant.Service {
	t.Helper()
	_, store := openTerminalTestDB(t)
	ctx, now := t.Context(), time.Now().UTC()
	if err := store.PutSetting(ctx, "assistant", map[string]any{
		"tasks_kernel": true, "machine_id": "dev-box", "main": "main-chat", "orchestration_policy": policy,
	}); err != nil {
		t.Fatal(err)
	}
	for _, td := range todos {
		if err := store.CreateTodo(ctx, db.TodoRow{ID: td.id, Title: "Roll out the remaining batches", ItemType: db.ItemTypeTask,
			Origin: td.supervisor, DueAt: td.due, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if td.unsupervised {
			continue
		}
		if err := store.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: td.id, Supervisor: td.supervisor,
			SupervisorSource: "manual", DoneWhen: []string{"Done"}, Reviews: json.RawMessage(`[]`), UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	return assistant.New(assistant.Options{Hub: &handoffTestHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
}

// postpone asks task_review to park todoID until ahead from now as the supervisor's own next step. wake "" leaves
// the wake condition to the hub.
func postpone(t *testing.T, svc *assistant.Service, supervisor, todoID string, ahead time.Duration, reason, wake string) string {
	t.Helper()
	res := postponeCall(t, svc, supervisor, todoID, ahead, reason, wake)
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("task_review(parked) for %s failed: %+v", todoID, res.Content)
	}
	return res.Content[0].Text
}

func postponeCall(t *testing.T, svc *assistant.Service, supervisor, todoID string, ahead time.Duration, reason, wake string) proto.ToolResult {
	t.Helper()
	evidence := map[string]any{"kind": "date", "next_actor": "internal"}
	if wake != "" {
		evidence["wake"] = wake
	}
	raw, _ := json.Marshal(map[string]any{"todo_id": todoID, "verdict": "parked", "waiting_on": "date",
		"until": time.Now().UTC().Add(ahead).Format(time.RFC3339), "reason": reason, "evidence": evidence})
	return svc.Tool(t.Context(), assistant.ToolCall{MachineID: "dev-box", SessionID: supervisor, Name: "task_review", Arguments: raw})
}

type dateParkView struct {
	ID          string `json:"id"`
	Supervision *struct {
		State  string `json:"state"`
		Parked *struct {
			Reason    string    `json:"reason"`
			Until     time.Time `json:"until"`
			WaitingOn string    `json:"waiting_on"`
			Evidence  *struct {
				Wake string `json:"wake"`
			} `json:"evidence"`
		} `json:"parked"`
	} `json:"supervision"`
}

func dateParkTodoView(t *testing.T, svc *assistant.Service, id string) dateParkView {
	t.Helper()
	list := request[struct {
		Todos []dateParkView `json:"todos"`
	}](t, svc, "GET", "/api/v1/todos", "full", nil, 200)
	for _, td := range list.Todos {
		if td.ID == id && td.Supervision != nil {
			return td
		}
	}
	t.Fatalf("supervised to-do %s not listed", id)
	return dateParkView{}
}

const asked = "was NOT parked. The owner was asked whether to postpone it"

func wantParkedDirectly(t *testing.T, svc *assistant.Service, id, out, reason, wake string) {
	t.Helper()
	if strings.Contains(out, asked) || !strings.Contains(out, "parked without asking the owner") {
		t.Fatalf("%s: the postponement did not park directly: %q", id, out)
	}
	v := dateParkTodoView(t, svc, id)
	p := v.Supervision.Parked
	if v.Supervision.State != "parked" || p == nil || p.Reason != reason || p.WaitingOn != "date" || p.Until.IsZero() {
		t.Fatalf("%s: the task does not show the park, its reason and wake time: %+v", id, v.Supervision)
	}
	if p.Evidence == nil || p.Evidence.Wake != wake {
		t.Fatalf("%s: wake condition = %+v, want %q", id, p.Evidence, wake)
	}
}

func wantConsentCard(t *testing.T, svc *assistant.Service, id, out string) {
	t.Helper()
	if !strings.Contains(out, asked) || strings.Contains(out, "parked without asking the owner") {
		t.Fatalf("%s: expected the consent card: %q", id, out)
	}
	if v := dateParkTodoView(t, svc, id); v.Supervision.State != "needs_user" || v.Supervision.Parked != nil {
		t.Fatalf("%s: consent card did not hold the park: %+v", id, v.Supervision)
	}
}

const overnight = "Our deployment queue is done for tonight; our next step can wait until morning"

func TestAutonomousOwnDatePostponementParksWithoutCard(t *testing.T) {
	soon := time.Now().UTC().Add(3 * time.Hour)
	later := time.Now().UTC().Add(48 * time.Hour)
	svc := newDateParkService(t, settings.OrchestrationAutonomous,
		dateParkTodo{id: "t_own", supervisor: "main-chat"},
		dateParkTodo{id: "t_filled", supervisor: "main-chat"},
		dateParkTodo{id: "t_before_due", supervisor: "main-chat", due: &later},
		dateParkTodo{id: "t_past_due", supervisor: "main-chat", due: &soon},
		dateParkTodo{id: "t_far", supervisor: "main-chat"},
		dateParkTodo{id: "t_side", supervisor: "side-chat"},
	)
	wake := "The supervisor continues the remaining deployment batch"
	wantParkedDirectly(t, svc, "t_own", postpone(t, svc, "main-chat", "t_own", 12*time.Hour, overnight, wake), overnight, wake)
	// A wake condition the hub fills in for the card is reworded when no card is shown.
	wantParkedDirectly(t, svc, "t_filled", postpone(t, svc, "main-chat", "t_filled", 6*time.Hour, overnight, ""),
		overnight, parkconsent.AutonomousWake)
	wantParkedDirectly(t, svc, "t_before_due", postpone(t, svc, "main-chat", "t_before_due", 12*time.Hour, overnight, wake), overnight, wake)

	// Still asks: past the task's committed deadline, more than 72 hours away, or from a conversation that is not
	// the main conversation, the background supervisor or a direction leader.
	wantConsentCard(t, svc, "t_past_due", postpone(t, svc, "main-chat", "t_past_due", 12*time.Hour, overnight, wake))
	wantConsentCard(t, svc, "t_far", postpone(t, svc, "main-chat", "t_far", parkconsent.AutonomousMaxAhead+time.Hour, overnight, wake))
	wantConsentCard(t, svc, "t_side", postpone(t, svc, "side-chat", "t_side", 12*time.Hour, overnight, wake))
}

func TestAutonomousThirdPostponementInARowAsks(t *testing.T) {
	svc := newDateParkService(t, settings.OrchestrationAutonomous, dateParkTodo{id: "t_chain", supervisor: "main-chat"})
	wake := "The supervisor continues the remaining deployment batch"
	reasons := []string{overnight,
		"The low-traffic window moved; our next step can wait until the new window",
		"Still outside the maintenance window; our next step can wait until it opens"}
	for i, reason := range reasons[:parkconsent.AutonomousMaxChain] {
		wantParkedDirectly(t, svc, "t_chain", postpone(t, svc, "main-chat", "t_chain", time.Duration(6+i)*time.Hour, reason, wake), reason, wake)
	}
	wantConsentCard(t, svc, "t_chain", postpone(t, svc, "main-chat", "t_chain", 8*time.Hour, reasons[parkconsent.AutonomousMaxChain], wake))
}

// Guided (the default) keeps the consent card for every supervisor, the main conversation included.
func TestGuidedOwnDatePostponementStillAsks(t *testing.T) {
	for _, policy := range []string{settings.OrchestrationGuided, "", settings.LegacyOrchestrationModelLed} {
		t.Run("policy="+policy, func(t *testing.T) {
			svc := newDateParkService(t, policy, dateParkTodo{id: "t_guided", supervisor: "main-chat"})
			out := postpone(t, svc, "main-chat", "t_guided", 12*time.Hour, overnight, "")
			wantConsentCard(t, svc, "t_guided", out)
			if !strings.Contains(out, "Only explicit agreement parks it; no answer and no deadline never count as consent.") {
				t.Fatalf("guided answer changed: %q", out)
			}
		})
	}
}

// A task with no supervision record (#29739 follow-up): the main conversation's date postponement of it under
// autonomous answers exactly as under guided, refused as before, and never reaches the autonomous limits.
func TestAutonomousPostponementOfUnsupervisedTaskAnswersAsGuided(t *testing.T) {
	answer := map[string]proto.ToolResult{}
	for _, policy := range []string{settings.OrchestrationGuided, settings.OrchestrationAutonomous} {
		svc := newDateParkService(t, policy, dateParkTodo{id: "t_bare", supervisor: "main-chat", unsupervised: true})
		answer[policy] = postponeCall(t, svc, "main-chat", "t_bare", 12*time.Hour, overnight, "")
		if v := dateParkTodoViewAny(t, svc, "t_bare"); v.Supervision != nil {
			t.Fatalf("%s: the refused postponement left supervision: %+v", policy, v.Supervision)
		}
	}
	g, a := answer[settings.OrchestrationGuided], answer[settings.OrchestrationAutonomous]
	if len(g.Content) == 0 || len(a.Content) == 0 || g.IsError != a.IsError || g.Content[0].Text != a.Content[0].Text {
		t.Fatalf("autonomous answer differs from guided:\n guided     %+v\n autonomous %+v", g, a)
	}
}

func dateParkTodoViewAny(t *testing.T, svc *assistant.Service, id string) dateParkView {
	t.Helper()
	list := request[struct {
		Todos []dateParkView `json:"todos"`
	}](t, svc, "GET", "/api/v1/todos", "full", nil, 200)
	for _, td := range list.Todos {
		if td.ID == id {
			return td
		}
	}
	t.Fatalf("to-do %s not listed", id)
	return dateParkView{}
}
