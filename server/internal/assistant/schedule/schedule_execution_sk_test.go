package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskExecutionSaveIsAtomicAndRevisionChecked(t *testing.T) {
	f := newFakeHubST().withMachine()
	st := newBatchFaultStore()
	s := newServiceOnSK(t, f, st)
	setTasks(s, Task{ID: "job", Title: "Before", Prompt: "Check files", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})
	body := `{"title":"After","prompt":"Check files","repeat":"interval","every_minutes":30,"enabled":true,"model":"test-model","model_revision":0,"cwd":"/work/project"}`
	st.setFailBatch(TasksKey)
	if r := request(s, "PUT", "/api/v1/assistant/tasks/job", body); r.Code == http.StatusOK {
		t.Fatal("failed transaction was accepted")
	}
	task, _ := taskByID(s, "job")
	record, err := s.host.Models().ModelRecord(context.Background(), "task.job")
	if err != nil || task.Title != "Before" || task.Cwd != "" || task.ExecutionMachineID != "" || record.Revision != 0 {
		t.Fatalf("partial save: %+v %+v %v", task, record, err)
	}
	st.setFailBatch("")
	if r := request(s, "PUT", "/api/v1/assistant/tasks/job", body); r.Code != http.StatusOK {
		t.Fatalf("save: %s", r.Body.String())
	}
	if r := request(s, "PUT", "/api/v1/assistant/tasks/job", body); r.Code != http.StatusConflict {
		t.Fatalf("stale edit: %d %s", r.Code, r.Body.String())
	}
	// Reconstruct the service to prove both settings survive a restart.
	restarted := newServiceOnSK(t, f, st)
	view, ok := restarted.TaskView(context.Background(), "job")
	if !ok || view.Model != "test-model" || view.Launcher != "claude" || view.Cwd != "/work/project" || view.ExecutionMachineID != "server" || view.ModelRevision != 1 {
		t.Fatalf("restart: %+v", view)
	}
}

func TestTaskExecutionRevisionOnlyEditRejectsStaleSave(t *testing.T) {
	s := newTestServiceSK(t, newFakeHubST().withMachine())
	setTasks(s, Task{ID: "job", Title: "Before", Prompt: "Check files", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})
	setModel(t, s, "task.job", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "test-model"})
	before := modelRecordOf(t, s, "task.job")
	edit := func(revision int64) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"title":"After","prompt":"Check files","repeat":"interval","every_minutes":30,"enabled":true,"model_revision":%d}`, revision)
		return request(s, "PUT", "/api/v1/assistant/tasks/job", body)
	}
	if r := edit(before.Revision - 1); r.Code != http.StatusConflict {
		t.Fatalf("stale revision-only edit: %d %s", r.Code, r.Body)
	}
	if task, _ := taskByID(s, "job"); task.Title != "Before" {
		t.Fatalf("stale edit saved the title: %+v", task)
	}
	if r := edit(before.Revision); r.Code != http.StatusOK {
		t.Fatalf("current revision-only edit: %d %s", r.Code, r.Body)
	}
	if task, _ := taskByID(s, "job"); task.Title != "After" {
		t.Fatalf("current edit did not save the title: %+v", task)
	}
	if after := modelRecordOf(t, s, "task.job"); after != before {
		t.Fatalf("title edit changed the model record: before=%+v after=%+v", before, after)
	}
}

func TestTaskExecutionChecksAdvertisedModelEffort(t *testing.T) {
	f := newFakeHubST().withMachine()
	agentModelsSK(f, map[string][]proto.AgentModel{"claude": {{ID: "test-model", Efforts: []string{"low"}}}})
	s := newTestServiceSK(t, f)
	body := `{"title":"Check","prompt":"Check files","repeat":"interval","every_minutes":30,"enabled":true,"model":"test-model","effort":"high"}`
	if r := request(s, "POST", "/api/v1/assistant/tasks", body); r.Code != http.StatusBadRequest {
		t.Fatalf("unsupported effort saved: %d %s", r.Code, r.Body.String())
	}
}

func TestTaskViewShowsManagedExecutionAgentWithoutNodeCatalog(t *testing.T) {
	f := newFakeHubST().withMachine()
	f.answerNode(assistantwire.DeviceLaunchersList, func(string, json.RawMessage) (any, error) {
		return nil, errors.New("synthetic catalog unavailable")
	})
	s := newTestServiceSK(t, f)
	putLaunchers(t, s, models.StoredLauncher{
		ManagedLauncher: proto.ManagedLauncher{Name: "task-wrapper", Agent: "codex", BaseURL: "https://provider.example"},
		Share:           models.ShareAll,
	})
	setTasks(s, Task{ID: "job", Prompt: "Check files", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})
	setModel(t, s, "task.job", assistantwire.ModelBinding{Provider: "launcher.task-wrapper", Model: "test-model"})

	view, ok := s.TaskView(t.Context(), "job")
	if !ok || view.ExecutionError != "" || view.Execution == nil ||
		view.Execution.Launcher != "task-wrapper" || view.Execution.Agent != "codex" {
		t.Fatalf("task execution view: found=%t execution=%+v error=%q", ok, view.Execution, view.ExecutionError)
	}
}

func TestTaskExecutionLegacyExplicitClear(t *testing.T) {
	for _, source := range []string{"", "origin"} {
		for _, field := range []string{"launcher", "effort"} {
			t.Run(source+"/"+field, func(t *testing.T) {
				f := newFakeHubST().withMachine()
				s := newTestServiceSK(t, f)
				setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Effort: "high"})
				setTasks(s, Task{ID: "job", Title: "Before", Prompt: "Check files", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true, MachineID: "server", SessionID: source})
				binding := assistantwire.ModelBinding{Effort: "high"}
				if field == "launcher" {
					binding.Provider = "launcher.claude"
				}
				setModel(t, s, "task.job", binding)
				before, _ := s.host.Models().ModelRecord(context.Background(), "task.job")
				body := fmt.Sprintf(`{"title":"After","prompt":"Check files","repeat":"interval","every_minutes":30,"enabled":true,"session_id":%q,%q:""}`, source, field)
				if r := request(s, "PUT", "/api/v1/assistant/tasks/job", body); r.Code != http.StatusOK {
					t.Fatalf("legacy clear: %d %s", r.Code, r.Body.String())
				}
				after, err := s.host.Models().ModelRecord(context.Background(), "task.job")
				task, _ := taskByID(s, "job")
				if err != nil || after.Binding != (assistantwire.ModelBinding{}) || after.Revision != before.Revision+1 || task.ExecutionMachineID != "" || task.SessionID != source {
					t.Fatalf("explicit clear became an echo or pin: task=%+v before=%+v after=%+v error=%v", task, before, after, err)
				}
			})
		}
	}
}
