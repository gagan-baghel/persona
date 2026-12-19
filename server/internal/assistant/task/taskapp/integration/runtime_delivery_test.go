package integration_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	wire "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

func mergedRuntimeStage(pr string, now time.Time) map[string]any {
	return map[string]any{
		"pr": pr, "pr_status": assistant.TodoPRStatus{URL: pr, State: "merged", CheckedAt: now},
		"deploy":   map[string]any{"pr": pr, "state": "out", "hub": "build", "checked_at": now, "gate": "Watch the release"},
		"delivery": assistant.TodoDelivery{State: "merged", Gate: "Watch the release", Unblock: "other", At: now},
	}
}

func TestReportTaskRuntimeSurvivesReloadWithSavedLabsPreferences(test *testing.T) {
	ctx, now := test.Context(), time.Now().UTC()
	_, store := openTerminalTestDB(test)
	const id = "todo_reload"
	mustSeedSetting(test, store.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Release", Origin: "owner", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
	mustSeedSetting(test, store.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: id, Supervisor: "owner", SupervisorSource: "manual", DoneWhen: []string{"Release"}, Reviews: json.RawMessage(`[]`), UpdatedAt: now}))
	_, err := store.LinkTodoAgent(ctx, id, "dev-box", "worker", "Worker", "/repo", "claude", "", now)
	mustSeedSetting(test, err)
	hub := &handoffTestHub{}
	hub.setSessions(proto.Session{SessionID: "worker", Status: proto.StatusWorking})
	stage := mergedRuntimeStage("https://github.com/example/app/pull/42", now)
	stage["phase"] = "reviewing"
	mustSeedSetting(test, store.PutSetting(ctx, db.TodoStagesKey, map[string]any{id: stage}))
	restart := func(on bool, gate string) *assistant.Service {
		mustSeedSetting(test, store.PutSetting(ctx, "assistant", map[string]any{"machine_id": "dev-box", "todos_v2": on, "delivery_gate": gate}))
		return assistant.New(assistant.Options{Hub: hub, Devices: devices.New(devices.Options{}), Store: func() assistant.Store { return store }})
	}
	read := func(service *assistant.Service) assistant.Todo {
		return request[struct {
			Todos []assistant.Todo `json:"todos"`
		}](test, service, "GET", "/api/v1/todos", "full", nil, 200).Todos[0]
	}
	service := restart(true, "live")
	if read(service).WaitState == nil {
		test.Fatal("the saved observation did not restore the live wait")
	}
	report := json.RawMessage(`{"kind":"progress","text":"Deployment was verified. Waiting on CI is unrelated.","wait_state":{"waiting_on":"dependency","wait_target":{"kind":"todo","ref":"todo_translation","summary":"Translated copy"},"reason":"The translation is still in progress","until":"2027-02-08T12:00:00+02:00"}}`)
	test.Run("concurrent update", func(group *testing.T) {
		group.Run("report", func(test *testing.T) {
			test.Parallel()
			if got := callAgentTool(test, service, "dev-box", "worker", "report_to_supervisor", report); got.IsError {
				test.Fatalf("structured report: %+v", got)
			}
		})
		group.Run("policy", func(test *testing.T) {
			test.Parallel()
			request[any](test, service, "PUT", "/api/v1/assistant?manager=assistant", "full", map[string]string{"delivery_gate": "merged"}, 200)
		})
	})
	want := read(service)
	wait := want.WaitState
	if want.Phase != "waiting" || wait == nil || wait.Until.Format(time.RFC3339) != "2027-02-08T10:00:00Z" || wait.WaitingOn != "dependency" || wait.Reason != "The translation is still in progress" {
		test.Fatalf("runtime state was not kept: %s %+v", want.Phase, wait)
	}
	for _, on := range []bool{false, true} {
		after := read(restart(on, "merged"))
		if after.Phase != want.Phase || after.Stage != want.Stage || !reflect.DeepEqual(after.WaitState, wait) || !reflect.DeepEqual(after.Delivery, want.Delivery) {
			test.Fatalf("todos_v2=%v after reload: phase=%s stage=%s wait=%+v delivery=%+v", on, after.Phase, after.Stage, after.WaitState, after.Delivery)
		}
	}
}

func TestRuntimeDeploymentRecoveryRealPG(test *testing.T) {
	ctx := test.Context()
	database, store := openTerminalTestDB(test)
	const pr = "https://github.com/example/app/pull/12"
	const other = "https://github.com/example/app/pull/13"
	now := time.Now().UTC().Truncate(time.Second)
	stages := map[string]any{}
	waits := map[string]wire.TaskWaitState{}
	for _, id := range []string{"automatic", "explicit", "user", "date", "dependency", "checks", "legacy"} {
		mustSeedSetting(test, database.CreateTodo(ctx, db.TodoRow{ID: id, Title: id, ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
		wait := wire.TaskWaitState{WaitingOn: wire.WaitExternal, Target: wire.TaskWaitTarget{Kind: wire.WaitTargetPR, Ref: pr}, Reason: "Watch the release"}
		stage := mergedRuntimeStage(pr, now)
		switch id {
		case "checks":
			stage["prs"] = []string{other}
			stage["prs_status"] = map[string]assistant.TodoPRStatus{other: {URL: other, State: "open", Checks: "pending", CheckedAt: now}}
			wait.Target.Ref, wait.Reason = other, "Running checks"
		case "user", "date", "dependency":
			wait.WaitingOn, wait.Until = wire.WaitKind(id), now.Add(time.Hour)
		}
		if id != "legacy" {
			waits[id] = wait
			stage["phase"], stage["wait_state"], stage["observed_wait"] = "waiting", wait, id == "automatic" || id == "checks"
		}
		stages[id] = stage
	}
	for _, change := range []bool{false, true} {
		floor := "merged"
		if change {
			floor = "live"
		}
		mustSeedSetting(test, store.PutSetting(ctx, "assistant", map[string]any{"delivery_gate": floor}))
		mustSeedSetting(test, store.PutSetting(ctx, db.TodoStagesKey, stages))
		svc := assistant.New(assistant.Options{Hub: inboxHub{}, Store: func() assistant.Store { return store }})
		read := func() map[string]assistant.Todo {
			rows := request[struct {
				Todos []assistant.Todo `json:"todos"`
			}](test, svc, "GET", "/api/v1/todos", "full", nil, 200)
			out := map[string]assistant.Todo{}
			for _, row := range rows.Todos {
				out[row.ID] = row
			}
			return out
		}
		if change {
			if read()["automatic"].WaitState == nil {
				test.Fatal("live lost its deployment wait")
			}
			request[any](test, svc, "PUT", "/api/v1/assistant?manager=assistant", "full", map[string]string{"delivery_gate": "merged"}, 200)
		}
		rows := read()
		for id := range stages {
			row := rows[id]
			if row.ID == "" || row.DoneAt != nil {
				test.Fatalf("%s: missing or closed", id)
			}
			switch id {
			case "automatic", "legacy":
				if row.WaitState != nil || row.Phase == "waiting" || row.Delivery == nil || row.Delivery.State != "merged" || row.Delivery.Gate != "" || row.Delivery.Unblock == "other" {
					test.Errorf("change=%v %s: phase=%s wait=%+v delivery=%+v", change, id, row.Phase, row.WaitState, row.Delivery)
				}
			default:
				want := waits[id]
				if row.Phase != "waiting" || row.WaitState == nil || *row.WaitState != want {
					test.Errorf("change=%v %s: lost wait: %+v, want %+v", change, id, row.WaitState, want)
				}
			}
		}
		var saved map[string]struct {
			Phase    string              `json:"phase"`
			Wait     *wire.TaskWaitState `json:"wait_state"`
			Observed bool                `json:"observed_wait"`
		}
		if _, err := store.Setting(ctx, db.TodoStagesKey, &saved); err != nil || saved["automatic"].Phase != "reviewing" || saved["automatic"].Wait != nil || saved["automatic"].Observed {
			test.Errorf("change=%v: stale stage after repair: %+v, %v", change, saved["automatic"], err)
		}
	}
}
