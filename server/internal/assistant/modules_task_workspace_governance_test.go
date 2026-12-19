package assistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskWorkspaceDecisionFencesPostgres(t *testing.T) {
	if !taskWorkspaceCompiled() {
		t.Skip("task-workspace is excluded from this build")
	}
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	enableTaskWorkspaceConfig(t, st)
	const first, second, personal = "todo_first", "todo_second", "todo_personal"
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-time.Minute)
	options := []DecisionOption{{Label: "Stage the rollout"}, {Label: "Wait"}}
	asks := make(map[string]acceptAsk)
	for _, id := range []string{first, second, personal} {
		row := db.TodoRow{ID: id, Title: id, Project: "release", CreatedAt: old, UpdatedAt: now}
		var supervisor string
		if id == personal {
			row.ItemType = db.ItemTypePersonal
		} else {
			row.ItemType, row.Origin, supervisor = db.ItemTypeTask, "conv1", "conv1"
		}
		mustDo(t, st.CreateTodo(ctx, row))
		if id != personal {
			_, err := st.LinkTodoAgent(ctx, id, "box", id, "Release Agent", "/code/app", "claude", "", old)
			mustDo(t, err)
		}
		reviews, err := json.Marshal([]TaskReview{{At: now, Verdict: reviewNeedsUser, Reason: "When should we ship?", Options: options}})
		mustDo(t, err)
		mustDo(t, st.PutTodoSupervision(ctx, db.TodoSupervisionRow{
			TodoID: id, Supervisor: supervisor, State: reviewNeedsUser, Reviews: reviews, UpdatedAt: now,
		}))
		asks[id] = acceptAsk{AskedAt: now, Conclusion: true, Outcome: outcomeDecide, NoCard: true,
			Reason: "When should we ship?", Options: options, Recommend: options[0].Label}
	}
	mustDo(t, st.PutSetting(ctx, acceptanceKey, asks))
	e := taskWorkspaceEnv(t, st)
	t.Cleanup(e.s.stopQuietTimers)
	e.f.setSessions("box", proto.Session{MachineID: "box", SessionID: first, Status: proto.StatusIdle},
		proto.Session{MachineID: "box", SessionID: second, Status: proto.StatusIdle})
	legacy := workspaceConfigJSON[assistantwire.TodoDecisionGroupsResponse](t, e, http.MethodGet, "/api/v1/todos/decisions/groups", "")
	if legacy.TotalPending != 3 || len(legacy.Groups) != 1 {
		t.Fatalf("legacy grouping should include the personal row: %+v", legacy)
	}
	// The workspace uses the existing grouping rules even with the compatibility projection switched off.
	setTodosV2Enabled(t, e.s, false)
	const groupsPath = taskWorkspacePrefix + "/decisions/groups"
	const batchPath = taskWorkspacePrefix + "/decisions/batch?manager=assistant"
	groups := workspaceConfigJSON[assistantwire.WorkspaceDecisionGroups](t, e, http.MethodGet, groupsPath, "")
	if groups.TotalPending != 2 || len(groups.Groups) != 1 || groups.Groups[0].CauseKind != assistantwire.TodoDecisionCauseKindSharedCause ||
		len(groups.Groups[0].Items) != 2 || groups.Groups[0].Count != 2 {
		t.Fatalf("grouped pending task decisions: %+v", groups)
	}
	current := now.Format(timeKeyLayout)
	for i, want := range []string{first, second} {
		if got := groups.Groups[0].Items[i]; got.TaskID.String() != want || string(got.AskID) != askDecisionPrefix+current || !got.AskedAt.Equal(now) {
			t.Fatalf("grouped decision %d does not carry the current fence: %+v", i, got)
		}
	}

	answer := func(id, ask, at string) string {
		return fmt.Sprintf(`{"task_id":%q,"option":"Wait","expected_ask_id":%q,"expected_asked_at":%q}`, id, ask, at)
	}
	post := func(items string, wantOK, wantFailed int) []assistantwire.WorkspaceDecisionResult {
		t.Helper()
		receipt := workspaceConfigJSON[assistantwire.WorkspaceDecisionReceipt](t, e, http.MethodPost, batchPath, `{"items":[`+items+`]}`)
		if receipt.Succeeded != wantOK || receipt.Failed != wantFailed || len(receipt.Results) != wantOK+wantFailed {
			t.Fatalf("batch result: %+v", receipt)
		}
		return receipt.Results
	}
	reject := func(got assistantwire.WorkspaceDecisionResult, id string, status int, code assistantwire.WorkspaceDecisionErrorCode) {
		t.Helper()
		if got.TaskID.String() != id || got.OK || got.Error == nil || got.Error.Status != status || got.Error.Code != code || got.Error.Message == "" {
			t.Fatalf("rejected decision = %+v, error %+v, want %s with status %d and code %q", got, got.Error, id, status, code)
		}
	}

	oldRound := old.Format(timeKeyLayout)
	valid := answer(first, askDecisionPrefix+current, current)
	wrongID := answer(second, askDecisionPrefix+oldRound, current)
	wrongTime := answer(second, askDecisionPrefix+current, oldRound)
	result := post(valid+","+wrongID, 1, 1)
	if result[0] != (assistantwire.WorkspaceDecisionResult{TaskID: first, OK: true}) {
		t.Fatalf("successful decision = %+v", result[0])
	}
	reject(result[1], second, http.StatusConflict, "ask_stale")
	for _, item := range []struct{ id, payload string }{{second, wrongTime}, {first, valid}} {
		reject(post(item.payload, 0, 1)[0], item.id, http.StatusConflict, "ask_stale")
	}
	for _, item := range []string{answer(second, "", current), answer(second, askDecisionPrefix+current, "")} {
		reject(post(item, 0, 1)[0], second, http.StatusBadRequest, "ask_fence_required")
	}
	if a, err := e.s.askRound(ctx, second, current); err != nil || a == nil {
		t.Fatalf("stale replies changed the pending round: ask=%+v, err=%v", a, err)
	}
	// The ledger can replace a round before the manager publishes its new ask. Even both matching cached values are stale.
	next := now.Add(time.Second)
	reviews, err := json.Marshal([]TaskReview{{At: next, Verdict: reviewNeedsUser, Reason: "Has the shipping window changed?", Options: options}})
	mustDo(t, err)
	mustDo(t, st.PutTodoSupervision(ctx, db.TodoSupervisionRow{
		TodoID: second, Supervisor: "conv1", State: reviewNeedsUser, Reviews: reviews, UpdatedAt: next,
	}))
	reject(post(answer(second, askDecisionPrefix+current, current), 0, 1)[0], second, http.StatusConflict, "ask_stale")
	if got := sentToAgent(e.f); len(got) != 1 {
		t.Fatalf("Agent deliveries = %v, want only the fresh answer", got)
	}
	for id, want := range map[string][]string{first: {"Wait"}, second: nil} {
		rows, err := st.ListTodoDecisions(ctx, id, false)
		mustDo(t, err)
		var got []string
		for _, row := range rows {
			got = append(got, row.Choice)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("durable decisions for %s = %v, want %v", id, got, want)
		}
	}
}
