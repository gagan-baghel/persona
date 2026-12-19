package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// routineTierFixture is the root's (testkit_schedule_test.go), whose TestRoutineTierOnCreate keeps it there: one
// computer with launchers alpha and beta, Main chat on alpha, and two profiles. Economy (in use) has only core, on
// alpha; performance has core on beta and deep. The root's fixture also kept the hub's hello free of the fake model
// (ownModels), which nothing here reads.
func routineTierFixture(t *testing.T) (*Component, *hubST) {
	t.Helper()
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "alpha", Source: "zshrc", Agent: "claude"}, {Name: "beta", Source: "zshrc", Agent: "claude"}}
	s := newTestServiceST(t, f)
	setTasks(s)
	efforts := []string{"low", "medium", "high", "xhigh", "max"}
	f.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{
			{ID: "default", Resolved: "m-default", Default: true, Efforts: efforts},
			{ID: "m-fast", Efforts: efforts},
			{ID: "m-deep", Efforts: efforts},
		}}, nil
	})
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.alpha", Model: "m-fast", Effort: "low"})
	putTierProfiles(t, s, "economy",
		map[string]models.ModelTier{"core": {Launcher: "alpha", Model: "m-fast", Effort: "medium"}},
		map[string]models.ModelTier{"core": {Launcher: "beta", Model: "m-deep", Effort: "high"}, "deep": {Launcher: "beta", Effort: "xhigh"}})
	return s, f
}

// putTierProfiles is the root's (testkit_models_test.go): two profiles (economy in use, unless active says otherwise)
// stored as a hub that has used them has.
func putTierProfiles(t *testing.T, s *Component, active string, economy, performance map[string]models.ModelTier) {
	t.Helper()
	ctx := context.Background()
	ps := models.ModelProfiles{Revision: 1, Profiles: []models.ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: economy},
		{ID: "performance", Name: "Performance", Tiers: performance},
	}}
	if err := s.host.Store().PutSetting(ctx, models.ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: active}); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleTierWithUnreadableLauncherCatalog(t *testing.T) {
	s, f := routineTierFixture(t)
	f.answerNode(assistantwire.DeviceLaunchersList, func(string, json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})
	ctx := models.WithLauncherRefresh(t.Context())
	if _, err := s.ResolveTaskTier(ctx, "core", "server", true); err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("binding a new tier without a launcher catalog: %v", err)
	}
	if got, err := s.TaskTierBinding(ctx, "core", "server"); err != nil || got.Provider != "launcher.alpha" {
		t.Fatalf("running the saved tier with temporarily unavailable discovery: %+v, %v", got, err)
	}
}

func TestTraexAssistantLauncherScope(t *testing.T) {
	s, _ := routineTierFixture(t)
	for _, tc := range []struct {
		id            string
		capable, want bool
	}{
		{"assistant", true, true}, {"schedule", true, true}, {"task.report", true, true},
		{"assistant", false, false}, {models.PurposeAgent, false, true}, {kb.PurposeMeetingRoom, true, false}, {models.PurposeLarkAgent, true, false},
	} {
		p := models.ModelPurpose{ID: tc.id, Kind: "launcher", MachineID: "server"}
		l := assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "traex", Agent: "traex", Source: "zshrc", Assistant: tc.capable}}
		if got := s.host.Models().ModelLauncherCompatible(p, l, nil); got != tc.want {
			t.Errorf("%s capable=%v: got %v", tc.id, tc.capable, got)
		}
	}
}

type variantDispatchHost struct {
	Host
	started TaskExecution
}

func (h *variantDispatchHost) StartTaskConversation(_ context.Context, _ Task, _ string, ex TaskExecution, _ string) (proto.Session, error) {
	h.started = ex
	return proto.Session{MachineID: ex.MachineID, SessionID: "scheduled-chat", Launcher: ex.Launcher}, nil
}

func TestScheduleModelVariantAndTierDispatch(t *testing.T) {
	ctx := t.Context()
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, Assistant: true}}
	const name = "example-agy"
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct{ Name, Purpose string }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.Name != name {
			return proto.LauncherModels{}, nil
		}
		return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: "sample-medium"}, {ID: "sample-high"}}}, nil
	})
	c := newTestServiceSK(t, f)
	putLaunchers(t, c, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: name, Agent: "agy", BaseURL: "https://gateway.example.com",
		Models: []proto.ProviderModel{{ID: "sample", Efforts: []string{"medium", "high"}}}}, Share: models.ShareAll})
	task := Task{ID: "example", Title: "Summary", Prompt: "Summarize", ExecutionMachineID: "server", Repeat: RepeatOnce}
	setTasks(c, task)
	model, effort, launcher := "sample", "medium", name
	if err := c.SetTaskModel(ctx, task.ID, &launcher, &model, &effort); err != nil {
		t.Fatalf("create follow-up: %v", err)
	}
	saved := modelRecordOf(t, c, "task."+task.ID).Binding
	if saved.Model != model || saved.Effort != effort {
		t.Fatalf("saved binding = %+v", saved)
	}
	putTierProfiles(t, c, "economy", map[string]models.ModelTier{"bulk": {Launcher: name, Model: model, Effort: effort}}, nil)
	host := &variantDispatchHost{Host: c.host}
	dispatch := New(host)
	for _, tier := range []string{"", "bulk"} {
		task.Tier = tier
		if tier != "" {
			if _, err := c.ResolveTaskTier(ctx, tier, "server", true); err != nil {
				t.Fatalf("create routine: %v", err)
			}
		}
		ex, err := c.TaskExecution(ctx, task, true)
		if err != nil {
			t.Fatalf("resolve tier %q: %v", tier, err)
		}
		host.started = TaskExecution{}
		_, _, err = dispatch.startScheduledConversation(ctx, task, task, "Summarize", ex, false, false, &scheduledDispatchTracker{})
		if err != nil || host.started.Model != "sample-medium" || host.started.Effort != "" {
			t.Fatalf("start tier %q: %+v, %v", tier, host.started, err)
		}
		params := TaskResumeParams(task, "Summarize", ex)
		err = c.host.Models().FinishModel(ctx, "task."+task.ID, params, assistantwire.ModelBinding{Provider: models.LauncherProvider(ex.Launcher), Model: ex.Model, Effort: ex.Effort})
		if err != nil || params["model"] != "sample-medium" || params["effort"] != nil {
			t.Fatalf("resume tier %q: %+v, %v", tier, params, err)
		}
	}
	task.Tier = ""
	for _, tc := range []struct{ model, effort string }{{"sample", "max"}, {"missing", "medium"}} {
		if err := c.validateTaskModel(ctx, task.ID, &launcher, &tc.model, &tc.effort); err == nil {
			t.Fatalf("creation accepted %+v", tc)
		}
		b := assistantwire.ModelBinding{Provider: models.LauncherProvider(name), Model: tc.model, Effort: tc.effort}
		if _, err := c.TaskExecution(ctx, task, true, b); err == nil {
			t.Fatalf("execution accepted %+v", tc)
		}
	}
}

// The execution declaration used by FinishModel reads admission groups on resume.
func (*modelsHostSK) AdmissionLauncherGroups(context.Context) ([]models.LauncherGroup, bool) {
	return nil, false
}

func TestTaskModelEffortOnlyPreflight(t *testing.T) {
	for _, inherited := range []string{"", "sample"} {
		f := newFakeHubST().withMachine()
		f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, Assistant: true}}
		c := newTestServiceSK(t, f)
		setTasks(c, Task{ID: "example", ExecutionMachineID: "server", Repeat: RepeatOnce})
		setModel(t, c, "assistant", assistantwire.ModelBinding{Provider: "launcher.agy", Model: inherited})
		f.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
			return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{
				{ID: "sample", Default: true, Efforts: []string{"low"}},
			}}, nil
		})
		effort := "high"
		var msg *i18n.Message
		err := c.validateTaskModel(t.Context(), "example", nil, nil, &effort)
		if !errors.As(err, &msg) || msg.Key != "assistant-models.err_effort_unsupported" {
			t.Fatalf("inherited %q: %v", inherited, err)
		}
	}
}

func TestTaskModelPreflightAllowsConcurrentWriter(t *testing.T) {
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, Assistant: true}}
	c := newTestServiceSK(t, f)
	setTasks(c, Task{ID: "example", ExecutionMachineID: "server", Repeat: RepeatOnce})
	ctx := t.Context()
	newer := assistantwire.ModelBinding{Provider: "launcher.agy", Model: "sample-low"}
	f.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
		// A competing save must be able to finish before discovery returns.
		done := make(chan error, 1)
		go func() { done <- c.host.Models().SaveModel(ctx, "task.example", models.ModelRecord{Binding: newer}) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("catalog read blocked the model writer")
		}
		return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: "sample-low"}, {ID: "sample-high"}}}, nil
	})
	launcher, model, effort := "agy", "sample", "high"
	if err := c.SetTaskModel(ctx, "example", &launcher, &model, &effort); !errors.Is(err, models.ErrModelConflict) {
		t.Fatalf("stale save = %v", err)
	}
	if got := modelRecordOf(t, c, "task.example"); got.Revision != 1 || got.Binding != newer {
		t.Fatalf("concurrent save lost: %+v", got)
	}
}
