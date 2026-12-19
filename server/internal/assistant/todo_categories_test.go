//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const todoCategoryPath = "/api/v1/todos/categories"

func saveCategoryFixture(t *testing.T, e *todoEnv, cfg assistantwire.TodoCategorySettings) assistantwire.TodoCategorySettings {
	t.Helper()
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return decodeTaskReply[assistantwire.TodoCategorySettings](t, e.must(http.MethodPut, todoCategoryPath, string(body)))
}

func TestTodoCategoriesSettingsAndLegacyReads(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, database *db.DB) {
		initial := decodeTaskReply[assistantwire.TodoCategorySettings](t, e.must(http.MethodGet, todoCategoryPath, ""))
		if initial.Enabled || initial.UseAI || initial.Categories == nil || len(initial.Categories) != 0 {
			t.Fatalf("initial config = %+v", initial)
		}
		old := e.create("Before setup")
		if body := e.must(http.MethodGet, "/api/v1/todos/"+old.ID, "").Body.String(); strings.Contains(body, `"category_`) {
			t.Fatalf("unconfigured read changed: %s", body)
		}
		initial.Enabled, initial.UseAI = true, true
		initial.Categories = []assistantwire.TodoCategory{
			{Name: "Follow-ups"},
			{Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "Review"}}},
		}
		cfg := saveCategoryFixture(t, e, initial)
		if cfg.Revision != 1 || cfg.Categories[1].ID == "" || cfg.Categories[1].Rules[0].Value != "review" {
			t.Fatalf("saved config = %+v", cfg)
		}
		e.s.todoCategories().UseClassifier(func(context.Context, assistantwire.TodoCategorySettings) assistantwire.TodoCategoryID {
			t.Error("Tier 1 hit should not use a model")
			return ""
		})
		created := e.create("Review changes")
		want := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[1].ID, CategorySource: assistantwire.TodoCategoryByRule}
		if created.TodoCategoryAssignment != want || e.get(created.ID).TodoCategoryAssignment != want {
			t.Fatalf("create/list assignments = %+v / %+v, want %+v", created.TodoCategoryAssignment, e.get(created.ID).TodoCategoryAssignment, want)
		}
		cfg.Categories[0], cfg.Categories[1] = cfg.Categories[1], cfg.Categories[0]
		cfg.Categories[0].Name = "Code review"
		cfg.Categories[0].Paused = true
		cfg.Enabled = false
		cfg = saveCategoryFixture(t, e, cfg)
		if cfg.Revision != 2 || cfg.Categories[0].ID != created.CategoryID || !cfg.Categories[0].Paused || cfg.Enabled {
			t.Fatalf("reordered config = %+v", cfg)
		}
		if res := e.do(http.MethodPut, todoCategoryPath, `{"revision":1,"categories":[]}`); res.Code != http.StatusConflict {
			t.Fatalf("stale config save: %d %s", res.Code, res.Body)
		}
		if res := e.do(http.MethodPut, todoCategoryPath, `{"revision":2,"categories":[{"name":"Same"},{"name":" same "}]}`); res.Code != http.StatusBadRequest {
			t.Fatalf("duplicated category name: %d %s", res.Code, res.Body)
		}
		if res := e.doAs(roleExtension, http.MethodGet, todoCategoryPath, ""); res.Code != http.StatusForbidden {
			t.Fatalf("extension settings read: %d %s", res.Code, res.Body)
		}
		if database != nil {
			recovered := newTodoEnv(t, database)
			got := decodeTaskReply[assistantwire.TodoCategorySettings](t, recovered.must(http.MethodGet, todoCategoryPath, ""))
			if got.Revision != cfg.Revision || recovered.get(created.ID).TodoCategoryAssignment != want {
				t.Fatalf("category state at restart: %+v, row %+v", got, recovered.get(created.ID))
			}
		}
	})
}

func TestTodoCategoryPausedAssignmentsSurviveEdits(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		var modelCalls atomic.Int32
		e.s.todoCategories().UseClassifier(func(_ context.Context, catalog assistantwire.TodoCategorySettings) assistantwire.TodoCategoryID {
			modelCalls.Add(1)
			return catalog.Categories[0].ID
		})
		cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{
			Enabled: true, UseAI: true, Categories: []assistantwire.TodoCategory{
				{Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "review"}}},
				{Name: "Delivery", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "ship"}}},
			},
		})
		byRule := e.create("Review the catalog")
		byAI := e.create("Prepare the catalog")
		waitFor(t, "an AI assignment before pause", func() bool {
			item := e.get(byAI.ID)
			return item != nil && item.CategorySource == assistantwire.TodoCategoryByAI
		})
		cfg.Categories[0].Paused = true
		cfg = saveCategoryFixture(t, e, cfg)

		for _, item := range []struct {
			id     string
			source assistantwire.TodoCategorySource
		}{
			{byRule.ID, assistantwire.TodoCategoryByRule},
			{byAI.ID, assistantwire.TodoCategoryByAI},
		} {
			t.Run(string(item.source), func(t *testing.T) {
				want := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: item.source}
				if before := e.get(item.id); before == nil || before.TodoCategoryAssignment != want {
					t.Fatalf("assignment before editing = %+v, want %+v", before, want)
				}
				for _, title := range []string{"Update the catalog", "Ship the catalog"} {
					e.must(http.MethodPatch, "/api/v1/todos/"+item.id, `{"title":"`+title+`"}`)
					if edited := e.get(item.id); edited == nil || edited.TodoCategoryAssignment != want {
						t.Fatalf("assignment after editing title to %q = %+v, want %+v", title, edited, want)
					}
				}
			})
		}

		waitFor(t, "category queue to drain", e.s.todoCategories().QueueIdle)
		if got := modelCalls.Load(); got != 1 {
			t.Errorf("model calls = %d, want only the initial AI fallback", got)
		}
	})
}

func TestTodoCategoriesInConversationWaitingFilter(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{
			Enabled: true, Categories: []assistantwire.TodoCategory{
				{Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "review"}}},
			},
		})
		created := decodeTaskReply[struct {
			Todo Todo `json:"todo"`
		}](t, e.must(http.MethodPost, "/api/v1/todos", `{"title":"Review the catalog","conversation_id":"catalog","waiting_kind":"external","waiting_on":"Partner confirmation"}`)).Todo
		e.must(http.MethodPost, "/api/v1/todos", `{"title":"Review the summary","conversation_id":"catalog","waiting_kind":"owner_action"}`)
		e.must(http.MethodPost, "/api/v1/todos", `{"title":"Review another catalog","conversation_id":"other","waiting_kind":"external"}`)

		response := e.must(http.MethodGet, "/api/v1/todos?conversation_id=catalog&waiting_kind=external", "")
		if revision := response.Header().Get(assistantwire.TodoRevisionHeader); revision != "" {
			t.Fatalf("filtered response carries the full-list revision %q", revision)
		}
		list := decodeTaskReply[struct {
			Todos []Todo `json:"todos"`
		}](t, response).Todos
		if len(list) != 1 || list[0].ID != created.ID {
			t.Fatalf("filtered list = %+v, want only %s", list, created.ID)
		}
		item := list[0]
		want := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: assistantwire.TodoCategoryByRule}
		if item.TodoCategoryAssignment != want {
			t.Fatalf("filtered category = %+v, want %+v", item.TodoCategoryAssignment, want)
		}
		if item.ConversationID != "catalog" || item.WaitingKind != "external" || item.WaitingOn != "Partner confirmation" {
			t.Fatalf("filtered conversation and waiting metadata = %q, %q, %q", item.ConversationID, item.WaitingKind, item.WaitingOn)
		}
	})
}

func TestTodoCategoryManualCorrectionLearnsAndLocks(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, database *db.DB) {
		cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{Enabled: true, Categories: []assistantwire.TodoCategory{
			{Name: "Old category", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "release checklist"}}},
			{Name: "Delivery"},
		}})
		item := e.create("Release checklist")
		base := "/api/v1/todos/" + item.ID
		before := e.s.trevision.listRevision()
		body := `{"category_id":"` + string(cfg.Categories[1].ID) + `"}`
		corrected := decodeTaskReply[assistantwire.TodoCategoryCorrection](t, e.must(http.MethodPut, base+"/category", body))
		if corrected.CategoryID != cfg.Categories[1].ID || corrected.CategorySource != assistantwire.TodoCategoryManual || corrected.Rule == nil {
			t.Fatalf("correction = %+v", corrected)
		}
		if after := e.s.trevision.listRevision(); before.categories == after.categories || before.rows != after.rows {
			t.Fatalf("manual write changed wrong revision: before=%+v after=%+v", before, after)
		}
		raw, _ := json.Marshal(corrected)
		learned := decodeTaskReply[assistantwire.TodoCategorySettings](t, e.must(http.MethodPut, base+"/category/rule", string(raw)))
		if len(learned.Categories[0].Rules) != 0 || len(learned.Categories[1].Rules) != 1 {
			t.Fatalf("learned settings = %+v", learned)
		}
		retry := decodeTaskReply[assistantwire.TodoCategorySettings](t, e.must(http.MethodPut, base+"/category/rule", string(raw)))
		if retry.Revision != learned.Revision {
			t.Fatal("repeated learning wrote another revision")
		}
		if follow := e.create("Prepare the release checklist"); follow.CategoryID != corrected.CategoryID || follow.CategorySource != assistantwire.TodoCategoryByRule {
			t.Fatalf("new matching to-do = %+v", follow.TodoCategoryAssignment)
		}
		e.must(http.MethodPut, base+"/category", `{"category_id":""}`)
		e.must(http.MethodPatch, base, `{"title":"Another release checklist"}`)
		if got := e.get(item.ID); got.CategorySource != assistantwire.TodoCategoryManual || got.CategoryID != "" {
			t.Fatalf("manual clear lost on edit: %+v", got)
		}
		if res := e.do(http.MethodPut, base+"/category/rule", string(raw)); res.Code != http.StatusConflict {
			t.Fatalf("stale suggestion: %d %s", res.Code, res.Body)
		}
		if database != nil {
			changed, err := database.SetTodoCategory(t.Context(), item.ID, assistantwire.TodoCategoryAssignment{
				CategoryID: corrected.CategoryID, CategorySource: assistantwire.TodoCategoryByAI,
			})
			if err != nil || changed {
				t.Fatalf("independent SQL writer replaced manual: changed=%v err=%v", changed, err)
			}
			e.must(http.MethodDelete, base, "")
			if rows, err := database.TodoCategoryAssignments(t.Context(), []string{item.ID}); err != nil || len(rows) != 0 {
				t.Fatalf("deleted to-do left an assignment: %+v %v", rows, err)
			}
		}
	})
}

func TestTodoCategoryAsyncRechecksManualAndInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*todoEnv, Todo, assistantwire.TodoCategorySettings)
		want   assistantwire.TodoCategorySource
	}{
		{name: "unmatched", want: assistantwire.TodoCategoryByAI},
		{name: "manual clear wins", want: assistantwire.TodoCategoryManual, change: func(e *todoEnv, item Todo, _ assistantwire.TodoCategorySettings) {
			e.must(http.MethodPut, "/api/v1/todos/"+item.ID+"/category", `{"category_id":""}`)
		}},
		{name: "new title matches rule", want: assistantwire.TodoCategoryByRule, change: func(e *todoEnv, item Todo, _ assistantwire.TodoCategorySettings) {
			e.must(http.MethodPatch, "/api/v1/todos/"+item.ID, `{"title":"Review the release"}`)
		}},
		{name: "settings changed", change: func(e *todoEnv, _ Todo, cfg assistantwire.TodoCategorySettings) {
			cfg.UseAI = false
			saveCategoryFixture(e.t, e, cfg)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTodoEnv(t, nil)
			called, release := make(chan struct{}), make(chan struct{})
			e.s.todoCategories().UseClassifier(func(ctx context.Context, catalog assistantwire.TodoCategorySettings) assistantwire.TodoCategoryID {
				close(called)
				select {
				case <-release:
					return catalog.Categories[0].ID
				case <-ctx.Done():
					return ""
				}
			})
			cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{Enabled: true, UseAI: true, Categories: []assistantwire.TodoCategory{
				{Name: "AI selected"}, {Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "review"}}},
			}})
			item := e.create("Prepare the catalog")
			if item.CategorySource != "" {
				t.Fatal("creating an unmatched to-do returned a classification before the model finished")
			}
			waitFor(t, "category model was called after creation", func() bool {
				select {
				case <-called:
					return true
				default:
					return false
				}
			})
			if tc.change != nil {
				tc.change(e, item, cfg)
			}
			close(release)
			waitFor(t, "category queue drained", e.s.todoCategories().QueueIdle)
			if got := e.get(item.ID); got.CategorySource != tc.want {
				t.Fatalf("category after model = %+v, want %q", got.TodoCategoryAssignment, tc.want)
			}
		})
	}
}

func TestTodoCategoryModelUsesConfiguredTriageOrKB(t *testing.T) {
	for _, purpose := range []string{"sorting", "knowledge"} {
		t.Run(purpose, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Model     string          `json:"model"`
					MaxTokens int             `json:"max_tokens"`
					Messages  json.RawMessage `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("model request: %v", err)
				}
				if request.Model != purpose || request.MaxTokens != 80 || !strings.Contains(string(request.Messages), "Read the guide") ||
					strings.Contains(string(request.Messages), "example/other") || strings.Contains(string(request.Messages), "Hidden") {
					t.Errorf("unexpected category model input: %+v", request)
				}
				namingReply(w, `{"category_id":"cat_read"}`)
			}))
			defer server.Close()
			f := newFakeHub().withMachine()
			f.ownModels = true
			model := &ai.Config{BaseURL: server.URL, APIKey: "fixture", Model: purpose, ReasoningEffort: "off"}
			if purpose == "sorting" {
				f.hello.Models.TriageAI = model
			} else {
				f.hello.Models.KBAI = model
			}
			s := newStorelessService(t, f)
			cfg, err := todocategory.Compile(assistantwire.TodoCategorySettings{Categories: []assistantwire.TodoCategory{
				{ID: "cat_read", Name: "Reading", Hint: "Guides and references"},
				{ID: "cat_hid", Name: "Hidden", Paused: true},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.todoCategories().AskModel(t.Context(), &cfg,
				newTodoCategorySignals("Read the guide", "", "", []string{"https://github.com/example/other"}, false)); got != "cat_read" {
				t.Fatalf("category model returned %q", got)
			}
		})
	}
}

type heldTodoCategoryResultStore struct {
	Store            *repositorystore.Store
	writing, release chan struct{}
}

func (st *heldTodoCategoryResultStore) FinishTodoCategoryAI(
	ctx context.Context, id, attempt string, categoryID assistantwire.TodoCategoryID, revision int64,
) (bool, error) {
	select {
	case <-st.writing:
	default:
		close(st.writing)
	}
	<-st.release
	return st.Store.FinishTodoCategoryAI(ctx, id, attempt, categoryID, revision)
}

func TestTodoCategoryResultWriteDoesNotDelayCreationOrDispatch(t *testing.T) {
	st := &heldTodoCategoryResultStore{
		Store: repositorystore.New(todoTestDB(t)), writing: make(chan struct{}), release: make(chan struct{}),
	}
	s, f := newTaskServiceOn(t, overrideRepos(st.Store, st))
	e := &todoEnv{t: t, s: s, f: f}
	t.Cleanup(func() {
		close(st.release)
		waitFor(t, "category queue to drain", e.s.todoCategories().QueueIdle)
	})
	e.s.todoCategories().UseClassifier(func(_ context.Context, catalog assistantwire.TodoCategorySettings) assistantwire.TodoCategoryID {
		return catalog.Categories[0].ID
	})
	cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{
		Enabled: true, UseAI: true, Categories: []assistantwire.TodoCategory{
			{Name: "AI selected"},
			{Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "review"}}},
		},
	})
	if got := e.create("Prepare the catalog"); got.CategorySource != "" {
		t.Fatalf("an unfinished AI attempt appeared on the wire: %+v", got.TodoCategoryAssignment)
	}
	select {
	case <-st.writing:
	case <-time.After(5 * time.Second):
		t.Fatal("AI result did not reach the store")
	}

	created := make(chan *httptest.ResponseRecorder, 1)
	go func() { created <- e.do(http.MethodPost, "/api/v1/todos", `{"title":"Review the release"}`) }()
	select {
	case res := <-created:
		if res.Code != http.StatusOK {
			t.Fatalf("create response = %d %s", res.Code, res.Body)
		}
		out := decodeTaskReply[struct {
			Todo Todo `json:"todo"`
		}](t, res).Todo
		if out.CategoryID != cfg.Categories[1].ID || out.CategorySource != assistantwire.TodoCategoryByRule {
			t.Fatalf("create did not return the immediate rule match: %+v", out.TodoCategoryAssignment)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("creation waited for a different to-do's AI result to be stored")
	}

	dispatched := make(chan error, 1)
	go func() {
		_, err := e.s.toolTaskPlan(t.Context(), "conv1", planArgs(true))
		dispatched <- err
	}()
	select {
	case err := <-dispatched:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task plan waited for a different to-do's AI result to be stored")
	}
	waitFor(t, "the dispatched task to link to its agent", func() bool {
		for _, item := range e.list() {
			if item.Origin == "conv1" && len(item.Agents) != 0 {
				return true
			}
		}
		return false
	})
}

func TestTodoCategoryDurableAIRequiresCurrentAttemptAndCatalog(t *testing.T) {
	database := todoTestDB(t)
	e := newTodoEnv(t, database)
	ctx := t.Context()
	item := e.create("Read the guide")
	cfg := saveCategoryFixture(t, e, assistantwire.TodoCategorySettings{
		Enabled: true, UseAI: true, Categories: []assistantwire.TodoCategory{{Name: "Reading"}},
	})
	categoryID := cfg.Categories[0].ID
	stage := func(token string) {
		t.Helper()
		if ok, err := database.StageTodoCategoryAI(ctx, item.ID, token); !ok || err != nil {
			t.Fatalf("stage AI attempt %s: ok=%v, err=%v", token, ok, err)
		}
	}
	finish := func(token string, revision int64, expected bool) {
		t.Helper()
		if changed, err := database.FinishTodoCategoryAI(ctx, item.ID, token, categoryID, revision); changed != expected || err != nil {
			t.Fatalf("finish AI attempt %s: changed=%v, err=%v, want changed=%v", token, changed, err, expected)
		}
	}
	stage("older-input")
	stage("current-input")
	finish("older-input", cfg.Revision, false)
	cfg = saveCategoryFixture(t, e, cfg)
	finish("current-input", cfg.Revision-1, false)
	stage("current-catalog")
	finish("current-catalog", cfg.Revision, true)
	if got := e.get(item.ID); got.CategoryID != categoryID || got.CategorySource != assistantwire.TodoCategoryByAI {
		t.Fatalf("AI result not visible after it committed: %+v", got.TodoCategoryAssignment)
	}
	stage("before-correction")
	e.must(http.MethodPut, "/api/v1/todos/"+item.ID+"/category", `{"category_id":""}`)
	finish("before-correction", cfg.Revision, false)
	if got := e.get(item.ID); got.CategoryID != "" || got.CategorySource != assistantwire.TodoCategoryManual {
		t.Fatalf("stale AI result replaced manual clear: %+v", got.TodoCategoryAssignment)
	}
}
