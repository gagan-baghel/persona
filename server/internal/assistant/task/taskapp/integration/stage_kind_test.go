package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskStageKindAndChangeSeen(t *testing.T) {
	for _, tc := range []struct {
		name     string
		readonly bool
		goal     string
		doneWhen []string
		changed  bool
		want     string
	}{
		{"changed always code", true, "Research only", nil, true, "code"},
		{"readonly stays general", true, "Fix the crash and open a PR", nil, false, "general"},
		{"explicit fix asks code", false, "Fix login crash", nil, false, "code"},
		{"negated change stays general", false, "Check the bug, do not edit the code", nil, false, "general"},
		{"conditional fix stays general", false, "If the check finds a bug, fix it", nil, false, "general"},
		{"verify fix stays general", false, "Verify the fix in staging", nil, false, "general"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskapp.TaskStageKind(tc.readonly, tc.goal, tc.doneWhen, tc.changed); got != tc.want {
				t.Fatalf("TaskStageKind = %q, want %q", got, tc.want)
			}
		})
	}
	if !taskapp.ChangeSeen("Done.\n<closeout status=\"done\" merged=\"no\" deployed=\"n/a\">\nartifact: commit 1a2b3c4\n</closeout>") {
		t.Fatal("expected commit artifact to report ChangeSeen=true")
	}
	if taskapp.ChangeSeen("Just checked the logs, no code changed.") {
		t.Fatal("expected plain text to report ChangeSeen=false")
	}
}

type stageOrderFakeStore struct {
	*resumeFakeStore
	mu           sync.Mutex
	plans        map[string]db.TaskPlanRow
	afterStart   *atomic.Bool
	isLinked     func() bool
	hookOnce     sync.Once
	inPatchCh    chan struct{}
	releasePatch chan struct{}
}

func newStageOrderFakeStore(afterStart *atomic.Bool) *stageOrderFakeStore {
	return &stageOrderFakeStore{
		resumeFakeStore: newResumeFakeStore(),
		plans:           map[string]db.TaskPlanRow{},
		afterStart:      afterStart,
		inPatchCh:       make(chan struct{}),
		releasePatch:    make(chan struct{}),
	}
}

func (s *stageOrderFakeStore) CreateTaskPlan(_ context.Context, p db.TaskPlanRow) error {
	s.mu.Lock()
	s.plans[p.ID] = p
	s.mu.Unlock()
	return nil
}

func (s *stageOrderFakeStore) TaskPlan(_ context.Context, id string) (*db.TaskPlanRow, error) {
	s.mu.Lock()
	p, ok := s.plans[id]
	s.mu.Unlock()
	if !ok {
		return nil, db.ErrTaskPlanNotFound
	}
	cp := p
	return &cp, nil
}

func (s *stageOrderFakeStore) TaskPlansByID(_ context.Context, ids []string) ([]db.TaskPlanRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.TaskPlanRow
	for _, id := range ids {
		if p, ok := s.plans[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *stageOrderFakeStore) TaskPlans(_ context.Context, conv string) ([]db.TaskPlanRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.TaskPlanRow
	for _, p := range s.plans {
		if conv == "" || p.Conversation == conv {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *stageOrderFakeStore) UpdateTaskPlan(_ context.Context, id, expect, state string, tasks json.RawMessage, now time.Time) (bool, error) {
	if s.afterStart.Load() && s.isLinked != nil && s.isLinked() {
		s.hookOnce.Do(func() {
			close(s.inPatchCh)
			<-s.releasePatch
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans[id]
	if !ok || (expect != "" && p.State != expect) {
		return false, nil
	}
	p.State = state
	if len(tasks) > 0 {
		p.Tasks = append(json.RawMessage(nil), tasks...)
	}
	p.UpdatedAt = now
	s.plans[id] = p
	return true, nil
}

type stageOrderFakeHub struct {
	*resumeFakeHub
	started *atomic.Bool
}

func (h *stageOrderFakeHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == assistantwire.DeviceSessionStart {
		h.started.Store(true)
		out, _ := json.Marshal(map[string]any{"session": proto.Session{SessionID: "s1", MachineID: "box", Agent: "claude", Cwd: "/code/app"}})
		return out, nil
	}
	if p.Method == "worktree.status" {
		out, _ := json.Marshal(proto.WorktreeStatus{Path: "/code/app", Branch: "main"})
		return out, nil
	}
	return h.resumeFakeHub.DeviceCall(ctx, p)
}

func TestStartPlanTaskRecordsStageKindBeforeLinkVisible(t *testing.T) {
	var started atomic.Bool
	baseHub := newResumeFakeHub()
	fh := &stageOrderFakeHub{resumeFakeHub: baseHub, started: &started}
	st := newStageOrderFakeStore(&started)
	_ = st.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id": "server",
		"main":       "conv1",
	})
	fh.setSessions("server", proto.Session{
		SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/u/.persona/assistant",
	})
	fh.setSessions("box", proto.Session{
		SessionID: "existing1", MachineID: "box", Agent: "claude", Status: proto.StatusIdle, PaneID: "%1", Cwd: "/code/app",
	})

	s := assistant.New(assistant.Options{
		Hub:   fh,
		Store: func() assistant.Store { return st },
		Logf:  func(string, ...any) {},
	})
	st.isLinked = func() bool {
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var resp struct {
			Todos []struct {
				Agents []struct {
					SessionID string `json:"session_id"`
				} `json:"agents"`
			} `json:"todos"`
		}
		return json.Unmarshal(body, &resp) == nil && len(resp.Todos) == 1 && len(resp.Todos[0].Agents) == 1
	}

	if _, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{
		"tasks": []map[string]any{{
			"title":      "Check login",
			"goal":       "Inspect login errors without modifying code",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"why":        "box has the repository",
			"prompt":     "Inspect the login handler",
			"done_when":  []string{"Report root cause"},
			"readonly":   true,
			"capability": "readonly",
		}},
	}); err != nil {
		t.Fatalf("task_plan: %v", err)
	}

	// Wait deterministically until startPlanTask has linked the Agent and entered post-link patchPlanTask.
	select {
	case <-st.inPatchCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for post-link patchPlanTask")
	}
	defer close(st.releasePatch)

	code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", code, body)
	}
	var resp struct {
		Todos []struct {
			ID        string `json:"id"`
			StageKind string `json:"stage_kind"`
			Agents    []struct {
				SessionID string `json:"session_id"`
			} `json:"agents"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || len(resp.Todos) != 1 {
		t.Fatalf("expected 1 todo, got %d (%s)", len(resp.Todos), body)
	}
	got := resp.Todos[0]
	if len(got.Agents) != 1 || got.Agents[0].SessionID != "s1" {
		t.Fatalf("expected agent s1 linked before patchPlanTask, got %+v", got.Agents)
	}
	if got.StageKind != "general" {
		t.Fatalf("StageKind right after link = %q, want \"general\" (#26261 race)", got.StageKind)
	}

	var stages map[string]struct {
		Kind           string    `json:"stage_kind"`
		Readonly       bool      `json:"readonly"`
		ReadonlyOrigin bool      `json:"readonly_origin"`
		ReadonlyAt     time.Time `json:"readonly_at"`
	}
	ok, err := st.Setting(t.Context(), db.TodoStagesKey, &stages)
	if err != nil || !ok {
		t.Fatalf("todo stages setting missing: ok=%v err=%v", ok, err)
	}
	stg := stages[got.ID]
	if stg.Kind != "general" || !stg.Readonly || !stg.ReadonlyOrigin || stg.ReadonlyAt.IsZero() {
		t.Fatalf("persisted stage right after link = %+v, want kind=general readonly/origin/at set", stg)
	}
}
