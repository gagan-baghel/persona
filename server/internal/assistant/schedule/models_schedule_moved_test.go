package schedule

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// The models tests that moved here from the root (#7891): models_test.go, models_import_test.go,
// models_permission_mode_test.go, schedule_execution_validation_test.go, launcher_recovery_test.go and
// launcher_list_cache_test.go. They read the schedule's own answers (the tasks it holds, TaskModelOn,
// TaskModelBaseline), so they run on the real schedule and the models component on modelsHostSM (host_sm_test.go).
// Their bodies are the root's; only the fixture lines changed.

func TestSixModelCategoriesCatalog(t *testing.T) {
	s, _ := modelServiceSM(t)
	setTasks(s, Task{ID: "one", Title: "不应出现在模型配置里的任务", Enabled: true})
	r := modelRequestSM(s, "GET", "", "")
	if r.Code != http.StatusOK {
		t.Fatal(r.Body.String())
	}
	var catalog struct {
		Purposes []models.ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, p := range catalog.Purposes {
		ids = append(ids, p.ID)
		if models.AgentsOverride(p.ID) {
			if p.CategoryID != "agent.new" || p.Parent != "agent.new" || len(p.Fields) == 0 {
				t.Fatalf("%s missing independent editor: %+v", p.ID, p)
			}
		} else if p.ID == models.PurposeLarkAgent || p.ID == models.PurposeLarkxGuest {
			if p.CategoryID != "assistant" || p.Parent != "assistant" || len(p.Fields) == 0 {
				t.Fatalf("%s must follow conversation defaults: %+v", p.ID, p)
			}
		} else if p.ID == models.PurposeMain || p.ID == models.PurposeSupervise || p.ID == kb.PurposeMeetingRoom {
			if p.CategoryID != "assistant" || p.Parent != "assistant" || p.Launch != "headless" || len(p.Uses) != 0 || len(p.Fields) == 0 {
				t.Fatalf("%s missing independent editor: %+v", p.ID, p)
			}
		} else if p.ID == kb.PurposeMeetingMinutes {
			if p.CategoryID != "kb" || p.Parent != "kb" || p.Launch != "" || len(p.Uses) != 0 || len(p.Fields) == 0 {
				t.Fatalf("%s missing independent editor: %+v", p.ID, p)
			}
		} else if p.CategoryID != p.ID || len(p.Uses) == 0 || len(p.Fields) == 0 {
			t.Fatalf("category missing scope or editor: %+v", p)
		}
	}
	want := []string{"assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate", models.PurposeAgent, models.PurposeLarkAgent, models.PurposeLarkxGuest, models.PurposeSupervise, kb.PurposeMeetingRoom, kb.PurposeMeetingMinutes, models.PurposeMain, models.PurposeReviewCode, models.PurposeReviewPlan}
	if !reflect.DeepEqual(ids, want) || !reflect.DeepEqual(ids, models.ModelConfigIDs) {
		t.Fatalf("catalog is not the ordered categories, the AI twin, Lark /agent, the private-chat guest research, the background supervisor and the two meeting purposes: %v", ids)
	}
}

func TestModelUsesAreReadOnlyAndIgnoreDeprecatedOverrides(t *testing.T) {
	s, _ := modelServiceSM(t)
	ctx := context.Background()
	setTasks(s, Task{ID: "one", Title: "任务", Launcher: "old-task", Model: "old-model", Effort: "low", Enabled: true})
	bindings := map[string]assistantwire.ModelBinding{
		"assistant":    {Provider: "launcher.conversation", Model: "conversation", Effort: "high"},
		"agent.new":    {Provider: "launcher.agent", Model: "agent", Effort: "xhigh"},
		"kb":           {Provider: "legacy.kb", Model: "processing"},
		"inbox.triage": {Provider: "legacy.triage", Model: "screening", Effort: "off"},
	}
	for id, binding := range bindings {
		setModel(t, s, id, binding)
	}
	ids := []string{}
	for _, p := range models.ModelPurposes {
		if p.Parent != "" && !models.OwnModelRecord(p.ID) { // the uses with a record of their own are set apart on purpose
			ids = append(ids, p.ID)
		}
	}
	for _, id := range ids {
		old := assistantwire.ModelBinding{Provider: "launcher.deprecated", Model: "deprecated", Effort: "low"}
		setModel(t, s, id, old)
		b, err := s.host.Models().ResolveModel(ctx, id)
		if err != nil || b != bindings[models.ModelCategoryID(id)] {
			t.Fatalf("%s did not follow its category: %+v %v", id, b, err)
		}
		p, err := s.host.Models().ModelPurpose(ctx, id, s.host.Models().ModelProviders(ctx))
		if err != nil || len(p.Fields) != 0 || p.Override != (assistantwire.ModelBinding{}) || p.CategoryID != models.ModelCategoryID(id) {
			t.Fatalf("%s exposed an editable use: %+v %v", id, p, err)
		}
		if r := modelRequestSM(s, "PATCH", id, `{"revision":1,"model":"another"}`); r.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted an individual override: %d %s", id, r.Code, r.Body.String())
		}
		stored, err := s.host.Models().ModelRecord(ctx, id)
		if err != nil || stored.Binding != old {
			t.Fatalf("deprecated record was destroyed: %+v %v", stored, err)
		}
	}
}

// One scheduled task can run on its own launcher, model and effort; the others keep following Main chat, and the
// pre-#1570 records (model_config.task.<id>) never come back.
func TestATaskCanOverrideMainChatAndOtherTasksFollowIt(t *testing.T) {
	s, f := modelServiceSM(t)
	ctx := context.Background()
	setTasks(s, Task{ID: "job", Title: "发布守护", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true},
		Task{ID: "other", Title: "巡检", Repeat: RepeatInterval, EveryMinutes: 60, Enabled: true})
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude", Source: "builtin"}, {Name: "cheap", Model: "cheap-default"}}}
	main := assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-opus-5-5", Effort: "high"}
	setModel(t, s, "assistant", main)
	// What a task had before #1570: still there, and not what the task runs.
	dormant := models.ModelRecord{Revision: 7, Binding: assistantwire.ModelBinding{Provider: "launcher.cheap", Model: "long-ago"}}
	if err := s.host.Store().PutSetting(ctx, models.ModelKey("task.job"), dormant); err != nil {
		t.Fatal(err)
	}
	if b, err := s.host.Models().ResolveModel(ctx, "task.job"); err != nil || b != main {
		t.Fatalf("the dormant record came back: %+v %v", b, err)
	}
	p := purposeOfSM(t, s, "task.job")
	if p.CategoryID != "assistant" || p.Parent != "assistant" || p.Revision != 0 || p.Override != (assistantwire.ModelBinding{}) ||
		p.InheritedFrom != models.PurposeName(i18n.ZhHans, "assistant") || len(p.Fields) == 0 || !slices.Contains(p.ProviderIDs, "launcher.cheap") ||
		p.Effective != main || p.MachineID != "server" {
		t.Fatalf("task purpose: %+v", p)
	}
	if p := purposeOfSM(t, s, "task.other"); p.Override != (assistantwire.ModelBinding{}) || p.Effective != main {
		t.Fatalf("a task without an override already differs: %+v", p)
	}
	// The task's own launcher, model and effort; its own record and revision.
	if r := modelRequestSM(s, "PATCH", "task.job", `{"revision":0,"provider":"launcher.cheap","model":"cheap-model","effort":"low"}`); r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if b, err := s.host.Models().ResolveModel(ctx, "task.job"); err != nil || b != (assistantwire.ModelBinding{Provider: "launcher.cheap", Model: "cheap-model", Effort: "low"}) {
		t.Fatalf("the task's override did not apply: %+v %v", b, err)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b != main {
		t.Fatalf("another task followed the first one's override: %+v", b)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "assistant"); b != main {
		t.Fatalf("Main chat changed: %+v", b)
	}
	var old models.ModelRecord
	if _, err := s.host.Store().Setting(ctx, models.ModelKey("task.job"), &old); err != nil || old != dormant {
		t.Fatalf("the dormant record was touched: %+v %v", old, err)
	}
	p = purposeOfSM(t, s, "task.job")
	if p.Revision != 1 || p.Override.Provider != "launcher.cheap" || p.Override.Model != "cheap-model" || p.InheritedFrom != "" {
		t.Fatalf("task purpose after the save: %+v", p)
	}
	// Back to Main chat with nulls, as any other purpose.
	if r := modelRequestSM(s, "PATCH", "task.job", `{"revision":1,"provider":null,"model":null,"effort":null}`); r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if b, err := s.host.Models().ResolveModel(ctx, "task.job"); err != nil || b != main {
		t.Fatalf("clearing did not return to Main chat: %+v %v", b, err)
	}
	// The schedule tools' sparse fields: a launcher alone takes that launcher's default model, and "" clears.
	text := func(v string) *string { return &v }
	if err := s.SetTaskModel(ctx, "other", text("cheap"), nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b.Provider != "launcher.cheap" || b.Model != "" || b.Effort != "" {
		t.Fatalf("tool launcher: %+v", b)
	}
	if err := s.SetTaskModel(ctx, "other", text("no-such-launcher"), nil, nil); err == nil {
		t.Fatal("an unknown launcher was accepted")
	}
	if err := s.SetTaskModel(ctx, "other", text(""), nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b != main {
		t.Fatalf("tool clear: %+v", b)
	}
	// A model alone pins the launcher the task runs on now, so a later Main chat change cannot pair it with another
	// agent; clearing returns it to whatever Main chat is then.
	if err := s.SetTaskModel(ctx, "other", nil, text("pinned-model"), nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b.Provider != "launcher.claude" || b.Model != "pinned-model" {
		t.Fatalf("model-only did not pin its launcher: %+v", b)
	}
	later := assistantwire.ModelBinding{Provider: "launcher.cheap", Model: "cheap-default"}
	setModel(t, s, "assistant", later)
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b.Provider != "launcher.claude" || b.Model != "pinned-model" {
		t.Fatalf("a later Main chat change moved the task: %+v", b)
	}
	if err := s.SetTaskModel(ctx, "other", text(""), nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.host.Models().ResolveModel(ctx, "task.other"); b != later {
		t.Fatalf("clearing after the pin: %+v", b)
	}
}

// One question decides whether an imported alias is hidden: the preview's hide and the import's agree, and an alias
// stays when something uses it or a computer would not get the provider in its place.
func TestImportHideCheck(t *testing.T) {
	laptop := []proto.Launcher{{Name: "acc", BaseURL: "https://a.example.com", Model: "a1"}}
	lang := func(s *Component) i18n.Lang { return s.host.Models().RequestCtxLang(context.Background()) }
	cases := []struct {
		name   string
		rc     map[string][]proto.Launcher
		remote map[string]hideRemoteSM
		setup  func(t *testing.T, s *Component)
		want   func(s *Component) models.ImportSource
		asked  []string // the other computers asked for their aliases (nil: none)
	}{
		{
			name: "a scheduled task runs on it",
			rc:   map[string][]proto.Launcher{"m1": laptop},
			setup: func(t *testing.T, s *Component) {
				addScheduledTaskSM(t, s, Task{ID: "t1", Title: "Nightly check", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true})
				if err := s.host.Models().SaveModelRecord(context.Background(), "task.t1", 0, assistantwire.ModelBinding{Provider: "launcher.acc"}); err != nil {
					t.Fatal(err)
				}
			},
			want: func(s *Component) models.ImportSource {
				return models.ImportSource{Alias: "acc", Hide: "in_use", Uses: []string{i18n.T(lang(s), "assistant-models_import.use_task", i18n.Args{"name": "Nightly check"})}}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, mux, asked := hideTestHubOnSM(t, &platformtest.MemStore{}, []models.ZshrcAlias{hideAliasSM}, c.rc, c.remote)
			if c.setup != nil {
				c.setup(t, s)
			}
			defer func() {
				if !slices.Equal(*asked, c.asked) {
					t.Errorf("asked %v, want %v", *asked, c.asked)
				}
			}()
			want := c.want(s)
			preview := want
			preview.File = "~/.bashrc"
			if got := previewSourcesSM(t, mux); !reflect.DeepEqual(got, []models.ImportSource{preview}) {
				t.Fatalf("preview %+v, want %+v", got, preview)
			}
			ctx := context.Background()
			before, hiddenBefore := importWatchedSM(t, s), s.host.Models().HiddenLaunchers(ctx)
			res := importAnswerSM(t, mux, `{"machine":"m1","providers":["acc"],"hide_aliases":true}`)
			wantHidden, wantKept := []string{}, []models.ImportSource{}
			switch want.Hide {
			case "ok":
				wantHidden = []string{"acc"}
			case "in_use", "elsewhere":
				wantKept = []models.ImportSource{want}
			}
			if !slices.Equal(res.Hidden, wantHidden) || !reflect.DeepEqual(res.Kept, wantKept) {
				t.Fatalf("hidden %v kept %+v, want %v %+v", res.Hidden, res.Kept, wantHidden, wantKept)
			}
			if hidden := s.host.Models().HiddenLaunchers(ctx); !slices.Equal(hidden, append(hiddenBefore, wantHidden...)) {
				t.Fatalf("launchers.hidden %v", hidden)
			}
			if after := importWatchedSM(t, s); after != before {
				t.Fatalf("the import changed what uses launchers:\n%s\n%s", before, after)
			}
		})
	}
}

func TestTraexHeadlessProfilePermission(t *testing.T) {
	s, _ := routineTierFixture(t)
	p := models.ModelProfile{ID: "sample", Name: "Sample", Purposes: map[string]assistantwire.ModelBinding{
		"assistant": {Provider: "launcher.traex", PermissionMode: "plan"},
	}}
	if err := s.host.Models().CheckModelProfileForSave(t.Context(), &p, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTaskPickerDefaultDoesNotChangeAssistantPicker(t *testing.T) {
	launcherWaitsSM(t, 2*time.Millisecond, 250*time.Millisecond) // the root's TestMain (main_test.go) and fastLauncherRecovery
	f := newFakeHubSM().withMachine()
	f.setSessions("remote")
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "main", Source: "zshrc"}},
		"remote": {{Name: "remote", Source: "zshrc"}, {Name: "interactive", Agent: "dsh", Source: "dsh"}},
	}
	s := newTestServiceSM(t, f)
	// The last successful discovery on the source computer establishes the inherited launcher's agent kind.
	s.host.Models().ModelsConfigState().Zshrc = map[string][]proto.Launcher{"server": {{Name: "main", Source: "zshrc"}}}
	s.host.Models().ModelsConfigState().ZshrcSync = map[string]models.LauncherSync{}
	f.setLauncherRecoverySM(map[string]assistantwire.LauncherRecovery{
		"remote": {WaitSeconds: 1, Fallbacks: map[string][]string{"main": {"remote"}}},
	})
	main := assistantwire.ModelBinding{Provider: "launcher.main", Model: "main-model", Effort: "high"}
	setModel(t, s, "assistant", main)
	for _, purpose := range []string{"assistant", "task", "assistant"} {
		r := request(s, "GET", "/api/v1/machines/remote/launchers?purpose="+purpose, "")
		var body struct {
			Default   struct{ Provider, Model, Effort string }
			Launchers []proto.Launcher
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &body) != nil {
			t.Fatalf("%s picker: %d %s", purpose, r.Code, r.Body.String())
		}
		wantProvider, wantModel, wantEffort := "main", "main-model", "high"
		if purpose == "task" {
			wantProvider, wantModel, wantEffort = "remote", "", ""
		}
		if body.Default.Provider != wantProvider || body.Default.Model != wantModel || body.Default.Effort != wantEffort {
			t.Errorf("%s picker inherited the other purpose's binding: %+v", purpose, body.Default)
		}
		for _, l := range body.Launchers {
			if l.Name == "interactive" {
				t.Errorf("%s picker offered an incompatible launcher", purpose)
			}
		}
	}
	if got, err := s.host.Models().ResolveModel(context.Background(), "assistant"); err != nil || got != main {
		t.Fatalf("picker changed the assistant configuration: %+v %v", got, err)
	}
}

func TestTaskBaselineUsesOnlyConfiguredRemoteFallback(t *testing.T) {
	launcherWaitsSM(t, 2*time.Millisecond, 100*time.Millisecond) // the root's fastLauncherBudget
	f := newFakeHubSM().withMachine()
	f.setSessions("remote")
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "main", Source: "zshrc"}},
		"remote": {{Name: "remote", Source: "zshrc"}},
	}
	s := newTestServiceSM(t, f)
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.main", Model: "selected-model"})
	f.setLauncherRecoverySM(map[string]assistantwire.LauncherRecovery{
		"remote": {WaitSeconds: 1},
	})
	if got, err := s.TaskModelBaseline(context.Background(), "remote"); err != nil || got.Provider != "launcher.main" {
		t.Fatalf("unconfigured remote fallback: %+v, err %v", got, err)
	}
	f.setLauncherRecoverySM(map[string]assistantwire.LauncherRecovery{
		"remote": {WaitSeconds: 1, Fallbacks: map[string][]string{"main": {"remote"}}},
	})
	if got, err := s.TaskModelBaseline(context.Background(), "remote"); err != nil || got.Provider != "launcher.remote" {
		t.Fatalf("configured remote fallback: %+v, err %v", got, err)
	}
	refreshes := 0
	for _, call := range launcherListCallsSM(f) {
		if call["refresh"] == true {
			refreshes++
		}
	}
	if refreshes == 0 {
		t.Fatal("a remote fallback was selected without fresh discovery")
	}
}

func TestTaskBaselineWaitsForRemoteLauncherRecovery(t *testing.T) {
	launcherWaitsSM(t, 2*time.Millisecond, launcherRecoverySecondSM) // the root's fastLauncherRecovery and productionWait(t, launcherRecoverySecond)
	f := newFakeHubSM().withMachine()
	f.setSessions("remote")
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "main", Source: "zshrc"}},
		"remote": {{Name: "remote", Source: "zshrc"}},
	}
	s := newTestServiceSM(t, f)
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.main", Model: "selected-model"})
	f.setLauncherRecoverySM(map[string]assistantwire.LauncherRecovery{
		"remote": {WaitSeconds: 1, Fallbacks: map[string][]string{"main": {"remote"}}},
	})
	type result struct {
		binding assistantwire.ModelBinding
		err     error
	}
	done := make(chan result, 1)
	go func() {
		binding, err := s.TaskModelBaseline(context.Background(), "remote")
		done <- result{binding: binding, err: err}
	}()
	waitForBusyCondition(t, 30*time.Second, "a fresh remote launcher read", func() bool {
		for _, call := range launcherListCallsSM(f) {
			if call["refresh"] == true {
				return true
			}
		}
		return false
	})
	f.mu.Lock()
	f.zshrc["remote"] = []proto.Launcher{{Name: "main", Source: "zshrc"}, {Name: "remote", Source: "zshrc"}}
	f.mu.Unlock()
	select {
	case got := <-done:
		if got.err != nil || got.binding.Provider != "launcher.main" {
			t.Fatalf("remote recovery was replaced by its configured fallback: %+v, err %v", got.binding, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("remote launcher recovery did not finish")
	}
}

func TestLauncherListCacheExplicitRefreshBypassesAndBackfills(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{name: "assistant refresh=1", query: "purpose=assistant&refresh=1"},
		{name: "assistant refresh=true", query: "purpose=assistant&refresh=true"},
		{name: "task refresh=1", query: "purpose=task&refresh=1"},
		{name: "task refresh=true", query: "purpose=task&refresh=true"},
		{name: "agent.new refresh=1", query: "purpose=agent.new&refresh=1"},
		{name: "default refresh=true", query: "refresh=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHubSM().withMachine()
			f.zshrc = map[string][]proto.Launcher{
				"server": {{Name: "v1", Source: "zshrc"}},
			}
			s := newTestServiceSM(t, f)

			baseQuery, _, _ := strings.Cut(tc.query, "refresh=")
			baseQuery = strings.TrimSuffix(baseQuery, "&")
			path := "/api/v1/machines/server/launchers"
			if baseQuery != "" {
				path += "?" + baseQuery
			}
			refreshPath := "/api/v1/machines/server/launchers?" + tc.query

			// Initial ordinary read populates cache with v1.
			r := request(s, "GET", path, "")
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"v1"`) {
				t.Fatalf("initial %s: %d %s", path, r.Code, r.Body.String())
			}

			// Node changes to v2; ordinary read still serves cached v1.
			f.mu.Lock()
			f.zshrc["server"] = []proto.Launcher{{Name: "v2", Source: "zshrc"}}
			f.mu.Unlock()
			r = request(s, "GET", path, "")
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"v1"`) || strings.Contains(r.Body.String(), `"v2"`) {
				t.Fatalf("cached read %s: %d %s", path, r.Code, r.Body.String())
			}
			if got := countLauncherListRPCsSM(f, "server"); got != 1 {
				t.Fatalf("RPCs before refresh = %d, want 1", got)
			}

			// Explicit refresh bypasses cache, forwards refresh:true, returns v2, and backfills cache.
			r = request(s, "GET", refreshPath, "")
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"v2"`) || strings.Contains(r.Body.String(), `"v1"`) {
				t.Fatalf("refresh %s: %d %s", refreshPath, r.Code, r.Body.String())
			}
			if got := countLauncherListRPCsSM(f, "server"); got != 2 {
				t.Fatalf("RPCs after refresh = %d, want 2", got)
			}
			params := launcherListCallsSM(f)
			if len(params) < 2 || params[len(params)-1]["refresh"] != true {
				t.Fatalf("refresh call params = %v, want refresh:true", params)
			}

			// Subsequent ordinary read sees backfilled v2 with no new RPC.
			r = request(s, "GET", path, "")
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"v2"`) {
				t.Fatalf("backfilled read %s: %d %s", path, r.Code, r.Body.String())
			}
			if got := countLauncherListRPCsSM(f, "server"); got != 2 {
				t.Fatalf("RPCs after backfilled read = %d, want 2", got)
			}
		})
	}
}
