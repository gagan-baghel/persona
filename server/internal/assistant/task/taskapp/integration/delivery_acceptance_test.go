package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// TestSupervisedDeliveryToolsRequireReview: a supervised delivery closes only through task_review. A delivery link on a
// code host Persona cannot read does not block that review (#31152): it is accepted on the supervisor's evidence, the
// reply names the unchecked link, and the review records it as unverified.
func TestSupervisedDeliveryToolsRequireReview(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	now := time.Now().UTC()
	const task = "todo_delivery"
	const delivery = "https://gitlab.example.test/team/project/-/merge_requests/7"
	mustSeedSetting(t, store.PutSetting(ctx, "assistant", map[string]any{"main": "owner", "tasks_kernel": true, "delivery_gate": "merged"}))
	mustSeedSetting(t, database.CreateTodo(ctx, db.TodoRow{ID: task, Title: "Deliver the change", Origin: "owner", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
	mustSeedSetting(t, database.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: task, Supervisor: "owner", State: "pending_review", Reviews: json.RawMessage(`[]`), UpdatedAt: now}))
	if _, _, err := store.ImportTodoRepositoryLinkDetails(ctx, task, []repository.LinkInput{{URL: delivery, Role: repository.LinkRoleDelivery}}, "explicit"); err != nil {
		t.Fatal(err)
	}
	service := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }})
	refuse := func(tool, args, want string) {
		t.Helper()
		result := service.Tool(ctx, assistant.ToolCall{Name: tool, MachineID: "test-machine", SessionID: "owner", Arguments: json.RawMessage(args)})
		if !result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, want) {
			t.Fatalf("%s: wanted refusal containing %q; got %+v", tool, want, result)
		}
	}
	for _, tool := range []string{"task_complete", "todo_complete"} {
		refuse(tool, `{"id":"todo_delivery"}`, "task_review")
	}
	refuse("task_review", `{"todo_id":"todo_delivery","verdict":"accepted","outcome":"cannot","reason":"No access","user_check":true}`, "user_check")
	if row, err := database.GetTodo(ctx, task); err != nil || row.DoneAt != nil {
		t.Fatalf("refusal closed the task: %+v, %v", row, err)
	}
	if ledger, err := database.ListTodoSupervision(ctx); err != nil || len(ledger) != 1 || ledger[0].State != "pending_review" || string(ledger[0].Reviews) != "[]" {
		t.Fatalf("refusal wrote the review ledger: %+v, %v", ledger, err)
	}
	result := service.Tool(ctx, assistant.ToolCall{Name: "task_review", MachineID: "test-machine", SessionID: "owner",
		Arguments: json.RawMessage(`{"todo_id":"todo_delivery","verdict":"accepted","note":"Reviewed the change"}`)})
	if result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, "Delivery of "+delivery+" was not checked") {
		t.Fatalf("task_review: wanted acceptance naming the unchecked delivery; got %+v", result)
	}
	if row, err := database.GetTodo(ctx, task); err != nil || row.DoneAt == nil {
		t.Fatalf("accepted review left the task open: %+v, %v", row, err)
	}
	ledger, err := database.ListTodoSupervision(ctx)
	var reviews []assistant.TaskReview
	if err == nil && len(ledger) == 1 {
		err = json.Unmarshal(ledger[0].Reviews, &reviews)
	}
	if err != nil || len(ledger) != 1 || !slices.ContainsFunc(reviews, func(r assistant.TaskReview) bool { return recordsUncheckedPR(r, delivery) }) {
		t.Fatalf("accepted review did not record the unchecked delivery: %+v, %v", ledger, err)
	}
}

// recordsUncheckedPR reports whether review is an acceptance that kept pr as a pull or merge request Persona could not read.
func recordsUncheckedPR(review assistant.TaskReview, pr string) bool {
	return review.Verdict == "accepted" && review.DeliveryVerification != nil &&
		slices.ContainsFunc(review.DeliveryVerification.Checks, func(c assistantwire.DeliveryCheck) bool {
			return c.Kind == assistantwire.DeliveryCheckPR && c.URL == pr && c.Status == assistantwire.DeliveryUnverified &&
				c.Reason == repository.PRFollowupReasonHostNotConnected
		})
}

// TestLegacyOwnerPassUnsupportedDeliveryHost: the owner's Pass on a legacy user_check review whose delivery link is on a
// code host Persona cannot read completes the task on the supervisor's evidence (#31152) and asks for no delivery recheck.
func TestLegacyOwnerPassUnsupportedDeliveryHost(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	const task = "todo_legacy"
	const mr = "https://gitlab.example.test/team/project/-/merge_requests/7"
	now := time.Now().UTC().Truncate(time.Second)
	asked := now.Format(time.RFC3339)
	mustSeedSetting(t, database.CreateTodo(ctx, db.TodoRow{ID: task, Title: "Verify the change", Origin: "owner", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
	reviews, err := json.Marshal([]assistant.TaskReview{{At: now, Verdict: "accepted", UserCheck: true}})
	mustSeedSetting(t, err)
	mustSeedSetting(t, database.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: task, Supervisor: "owner", State: "user_check", Reviews: reviews, UpdatedAt: now}))
	mustSeedSetting(t, store.PutSetting(ctx, "assistant.acceptance", map[string]any{task: map[string]string{"asked_at": asked}}))
	_, _, err = store.ImportTodoRepositoryLinkDetails(ctx, task, []repository.LinkInput{{URL: mr, Role: repository.LinkRoleDelivery}}, "explicit")
	mustSeedSetting(t, err)
	service := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }})
	writer := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/tasks/"+task+"/accept", strings.NewReader(`{"asked_at":"`+asked+`"}`))
	service.ServeHTTP(writer, req)
	if body := writer.Body.String(); writer.Code != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("Pass: wanted 200 ok, got %d %s", writer.Code, body)
	}
	if row, err := database.GetTodo(ctx, task); err != nil || row.DoneAt == nil {
		t.Fatalf("Pass left the task open: %+v, %v", row, err)
	}
	if ledger, err := database.ListTodoSupervision(ctx); err != nil || len(ledger) != 1 || strings.Contains(string(ledger[0].Reviews), "delivery_recheck") {
		t.Fatalf("Pass asked for a delivery recheck: %+v, %v", ledger, err)
	}
}
