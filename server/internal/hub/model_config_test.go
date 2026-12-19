package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The model configuration's own tests are the assistant's (internal/assistant/models/models_host_test.go, and
// internal/assistant/models_test.go for the root-wired ones); these are the hub's end of it: the routes relayed, the
// task purposes as the assistant reports them.

type modelTestStore struct {
	sharedStore
	mu     sync.Mutex
	values map[string]json.RawMessage
	fail   bool
}

func (s *modelTestStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return false, errors.New("database unavailable")
	}
	raw, ok := s.values[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}
func (s *modelTestStore) PutSetting(_ context.Context, key string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("database unavailable")
	}
	raw, err := json.Marshal(v)
	if err == nil {
		s.values[key] = raw
	}
	return err
}

// modelTestHub is a hub whose mux has the model configuration's routes, relayed to the assistant (connectAssistant
// connects it: the model configuration is its, models.go there).
func modelTestHub(t *testing.T) (*Hub, *http.ServeMux) {
	h := newTestHub(t)
	h.store = &modelTestStore{values: map[string]json.RawMessage{}}
	mux := http.NewServeMux()
	h.assistantRoutesRelayed(mux)
	return h, mux
}
func modelRequest(mux http.Handler, method, id, body string) *httptest.ResponseRecorder {
	path := "/api/v1/model-config"
	if id != "" {
		path += "/purposes/" + id
	}
	r := httptest.NewRecorder()
	mux.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
	return r
}

func TestTaskModelConfigurationSurvivesOrdinaryTaskSave(t *testing.T) {
	h, mux := modelTestHub(t)
	setManagerJSON(t, h, "assistant.launcher", "claude")
	seedTasks(t, h, schedule.Task{ID: "one", Title: "任务", Prompt: "x", Repeat: "interval", EveryMinutes: 30, Enabled: true})
	connectAssistant(t, h)
	r := modelRequest(mux, "PATCH", "assistant", `{"revision":0,"provider":"launcher.claude","model":"exact","effort":"high"}`)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	request := httptest.NewRequest("PUT", "/api/v1/assistant/tasks/one", strings.NewReader(`{"title":"新任务","prompt":"y","repeat":"interval","every_minutes":45,"enabled":true}`))
	result := httptest.NewRecorder()
	mux.ServeHTTP(result, request)
	if result.Code != 200 {
		t.Fatal(result.Body.String())
	}
	var detail struct {
		Purpose struct {
			Effective assistantwire.ModelBinding `json:"effective"`
		} `json:"purpose"`
	}
	r = modelRequest(mux, "GET", "task.one", "")
	if err := json.Unmarshal(r.Body.Bytes(), &detail); err != nil || detail.Purpose.Effective.Model != "exact" || detail.Purpose.Effective.Effort != "high" {
		t.Fatalf("ordinary task edit overwrote model: %s %v", r.Body.String(), err)
	}
}

func TestModelInheritanceCatalogThroughHubIncludesExistingTaskOverride(t *testing.T) {
	h, mux := modelTestHub(t)
	seedTasks(t, h, schedule.Task{ID: "owned", Title: "Task with a model", Prompt: "Read updates"},
		schedule.Task{ID: "inherited", Title: "Task following defaults", Prompt: "Read updates"})
	store := assistantStoreOf(t, h)
	for _, id := range []string{"owned", "removed"} {
		if err := store.PutSetting(t.Context(), "model_config.overrides.v1.task."+id,
			map[string]any{"revision": 1, "binding": assistantwire.ModelBinding{Model: "task-model"}}); err != nil {
			t.Fatal(err)
		}
	}
	connectAssistant(t, h)
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/v1/model-config?view=inheritance", nil))
	var result struct {
		assistantwire.ModelInheritanceCatalog
		Purposes []struct {
			ID          string                                `json:"id"`
			Inheritance assistantwire.ModelPurposeInheritance `json:"inheritance"`
		} `json:"purposes"`
	}
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &result) != nil ||
		result.LayoutVersion != 1 || result.Counts.Total != 1 || result.Counts.ByRoot["assistant"] != 1 {
		t.Fatalf("inheritance catalog: %d %s", resp.Code, resp.Body.String())
	}
	var tasks []string
	for _, p := range result.Purposes {
		if strings.HasPrefix(p.ID, "task.") {
			tasks = append(tasks, p.ID)
			if p.Inheritance.ParentID != "assistant" || p.Inheritance.Reset == nil {
				t.Fatalf("task inheritance: %+v", p)
			}
		}
	}
	if len(tasks) != 1 || tasks[0] != "task.owned" {
		t.Fatalf("unexpected task purposes: %v", tasks)
	}
}
