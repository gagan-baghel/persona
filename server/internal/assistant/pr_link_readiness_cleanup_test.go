//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
)

func TestPRLifecycleLinkEditsPruneOnlyStageDelta(t *testing.T) {
	ctx := t.Context()
	const (
		legacy = "https://github.com/o/r/pull/601"
		keep   = "https://github.com/o/r/pull/602"
		remove = "https://github.com/o/r/pull/603"
		demote = "https://github.com/o/r/pull/604"
	)
	type expectation struct {
		current string
		history []string
		other   []string
		subs    []string
	}
	for _, tc := range []struct {
		name string
		edit func(*testing.T, *Service, *prLifecycleStore, string, int64)
		want expectation
	}{
		{
			name: "links set demotes and removes",
			edit: func(t *testing.T, s *Service, st *prLifecycleStore, id string, revision int64) {
				_, err := s.setTodoRepositoryLinks(ctx, id, "repo_1", repository.LinksInput{ExpectedRevision: &revision, Links: []repository.LinkInput{
					{URL: keep}, {URL: demote, Role: repository.LinkRoleReference},
				}})
				if err != nil {
					t.Fatal(err)
				}
			},
			want: expectation{current: keep, history: []string{legacy}, other: []string{legacy}, subs: []string{keep}},
		},
		{
			name: "whole set removes every saved binding but preserves unbound legacy",
			edit: func(t *testing.T, s *Service, st *prLifecycleStore, id string, revision int64) {
				catalog := int64(0)
				_, err := s.setTodoRepositories(ctx, id, repository.SetInput{ExpectedRevision: &revision, ExpectedCatalogRevision: &catalog, Repositories: []repository.TaskInput{}})
				if err != nil {
					t.Fatal(err)
				}
			},
			want: expectation{current: legacy, other: []string{}, subs: []string{}},
		},
		{
			name: "add demotes an existing delivery",
			edit: func(t *testing.T, s *Service, st *prLifecycleStore, id string, revision int64) {
				args := fmt.Sprintf(`{"id":%q,"links":[{"url":%q,"role":"reference"}]}`, id, demote)
				if _, err := s.toolTodoRepositoryLinksAdd(ctx, "", "", "todo_repository_links_add", json.RawMessage(args)); err != nil {
					t.Fatal(err)
				}
				set, err := st.TodoRepositories(ctx, id)
				if err != nil || lifecycleLinks(set)[demote].Provenance != repository.LinkProvenanceUnbound {
					t.Fatalf("demoted provenance = %+v, %v", lifecycleLinks(set)[demote], err)
				}
			},
			want: expectation{current: remove, history: []string{legacy, keep}, other: []string{keep, legacy}, subs: []string{keep, remove}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newPRLifecycleStore()
			s, _ := newQuietServiceOn(t, st)
			todo, err := s.createPlainTodo(ctx, "stage delta", "", db.TodoEdit{})
			if err != nil {
				t.Fatal(err)
			}
			st.setRepo(todo.ID, repository.TaskSet{Revision: 1, Repositories: []repository.TaskRepository{{
				RepoID: "repo_1",
				SourceSnapshot: repository.SourceSnapshot{Identity: repository.Identity{
					Provider: "github", InstanceURL: "https://github.com", Path: "o/r", CanonicalURL: "https://github.com/o/r",
				}},
				Links: []repository.TaskLink{
					{Kind: "pull_request", CanonicalURL: keep},
					{Kind: "pull_request", CanonicalURL: remove},
					{Kind: "pull_request", CanonicalURL: demote},
				},
			}}})
			st.setSeen(todo.ID, keep, remove, demote)
			for _, pr := range []string{legacy, keep, remove, demote} {
				s.setTaskStage(ctx, todo.ID, "review", pr)
			}
			s.reports.mu.Lock()
			stage := s.reports.stages[todo.ID]
			stage.PRStatus = &TodoPRStatus{URL: demote, State: "open", HeadOID: "demote-head"}
			stage.EarlierPRStatus = map[string]TodoPRStatus{
				legacy: {URL: legacy, State: "open", HeadOID: "legacy-head"},
				keep:   {URL: keep, State: "open", HeadOID: "keep-head"},
				remove: {URL: remove, State: "open", HeadOID: "remove-head"},
			}
			s.reports.stages[todo.ID] = stage
			s.reports.mu.Unlock()
			s.todos.mu.Lock()
			s.todos.todos[todo.ID].PRStatus = stage.PRStatus
			s.todos.todos[todo.ID].OtherPRs = stage.otherPRFacts()
			s.todos.mu.Unlock()
			if err := st.UpsertPRFollowups(ctx, todo.ID, fupSup, "conv_origin", []string{keep, remove, demote}, time.Now().UTC().Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			set, err := st.TodoRepositories(ctx, todo.ID)
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(t, s, st, todo.ID, set.Revision)

			got := todoNow(s, todo.ID)
			if got.PRURL != tc.want.current || !slices.Equal(got.PRs, tc.want.history) {
				t.Fatalf("stage PRs after edit = current %q history %v; want %q, %v", got.PRURL, got.PRs, tc.want.current, tc.want.history)
			}
			if got.Stage != "review" || got.DoneAt != nil {
				t.Fatalf("edit changed lifecycle/stage: %+v", got)
			}
			if got.PRStatus == nil || got.PRStatus.URL != tc.want.current {
				t.Fatalf("current PR facts = %+v, want %s", got.PRStatus, tc.want.current)
			}
			var other []string
			for _, facts := range got.OtherPRs {
				other = append(other, facts.URL)
			}
			if !slices.Equal(other, tc.want.other) {
				t.Fatalf("other PR facts = %v, want %v", other, tc.want.other)
			}
			var persisted map[string]todoStage
			raw, ok := st.Raw(reportStagesKey)
			if !ok || json.Unmarshal(raw, &persisted) != nil {
				t.Fatalf("stage ledger was not persisted: %s", raw)
			}
			if stage := persisted[todo.ID]; stage.PR != tc.want.current || !slices.Equal(stage.PRs, tc.want.history) {
				t.Fatalf("persisted stage = current %q history %v; want %q, %v", stage.PR, stage.PRs, tc.want.current, tc.want.history)
			}
			rows, err := st.ListPRFollowups(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var subs []string
			for _, row := range rows {
				subs = append(subs, row.PRURL)
			}
			slices.Sort(subs)
			wantSubs := slices.Clone(tc.want.subs)
			slices.Sort(wantSubs)
			if !slices.Equal(subs, wantSubs) {
				t.Fatalf("follow-ups after edit = %v, want %v", subs, wantSubs)
			}
		})
	}

	t.Run("number-only reference cleans a legacy stage import", func(t *testing.T) {
		const target = "https://github.com/o/r/pull/605"
		st := newPRLifecycleStore()
		s, _ := newQuietServiceOn(t, st)
		todo, err := s.createPlainTodo(ctx, "number-only reference", "", db.TodoEdit{})
		if err != nil {
			t.Fatal(err)
		}
		st.setRepo(todo.ID, repository.TaskSet{Revision: 1, Repositories: []repository.TaskRepository{{
			RepoID: "repo_1",
			SourceSnapshot: repository.SourceSnapshot{Identity: repository.Identity{
				Provider: "github", InstanceURL: "https://github.com", Path: "o/r", CanonicalURL: "https://github.com/o/r",
			}},
			Links: []repository.TaskLink{},
		}}})
		s.setTaskStage(ctx, todo.ID, "review", target)
		if err := st.UpsertPRFollowups(ctx, todo.ID, fupSup, "conv_origin", []string{target}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		before, err := st.TodoRepositories(ctx, todo.ID)
		if err != nil || len(lifecycleLinks(before)) != 0 {
			t.Fatalf("target was bound before legacy import: %+v, %v", before, err)
		}
		revision := before.Revision
		_, err = s.setTodoRepositoryLinks(ctx, todo.ID, "repo_1", repository.LinksInput{
			ExpectedRevision: &revision,
			Links:            []repository.LinkInput{{Kind: "pull_request", Number: "605", Role: repository.LinkRoleReference}},
		})
		if err != nil {
			t.Fatal(err)
		}
		after, err := st.TodoRepositories(ctx, todo.ID)
		if err != nil || lifecycleLinks(after)[target].Role != repository.LinkRoleReference {
			t.Fatalf("number-only reference was not committed: %+v, %v", after, err)
		}
		if got := todoNow(s, todo.ID); got.PRURL != "" || len(got.PRs) != 0 {
			t.Fatalf("number-only reference left in-memory stage PRs: %+v", got)
		}
		var persisted map[string]todoStage
		raw, ok := st.Raw(reportStagesKey)
		if !ok || json.Unmarshal(raw, &persisted) != nil || persisted[todo.ID].PR != "" || len(persisted[todo.ID].PRs) != 0 {
			t.Fatalf("number-only reference left persisted stage PRs: %s", raw)
		}
		rows, err := st.ListPRFollowups(ctx)
		if err != nil || len(rows) != 0 {
			t.Fatalf("number-only reference left follow-ups: %+v, %v", rows, err)
		}
	})
}

func TestPRLifecycleReadinessFiltersEvidenceAndKeepsDeliveryControl(t *testing.T) {
	ctx := t.Context()
	const (
		reference = "https://github.com/example/app/pull/611"
		removed   = "https://github.com/example/app/pull/612"
		delivery  = "https://github.com/example/app/pull/613"
	)
	for _, v2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("todos_v2=%v", v2), func(t *testing.T) {
			st := newPRLifecycleStore()
			s, _ := newTodoReadyService(t, st)
			setTodosV2Enabled(t, s, v2)
			root := createRequestAndPiece(t, s, "conv1", "request", "", "", nil)
			pre := createRequestAndPiece(t, s, "conv1", "upstream", "", root.ID, nil)
			dep := createRequestAndPiece(t, s, "conv1", "dependent", "", root.ID, []string{pre.ID})
			st.setRepo(pre.ID, repository.TaskSet{Repositories: []repository.TaskRepository{{
				RepoID: "repo_1",
				Links:  []repository.TaskLink{{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference}},
			}}})
			st.setSeen(pre.ID, reference, removed)
			s.todos.mu.Lock()
			s.todos.todos[pre.ID].PRURL = removed
			s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{URL: removed, State: "merged", CheckedAt: time.Now().UTC()}
			s.todos.mu.Unlock()
			summary, err := s.ReconcileTodoBlockers(ctx, pre.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(summary.ResolvedIDs) != 0 {
				t.Fatalf("removed merged PR resolved blockers: %+v", summary)
			}
			if prereqs, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
				t.Fatalf("removed merged PR readiness = %+v, %v, %v; want blocked", prereqs, ready, err)
			}

			st.setRepo(pre.ID, repository.TaskSet{Repositories: []repository.TaskRepository{{
				RepoID: "repo_1",
				Links: []repository.TaskLink{
					{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference},
					{Kind: "pull_request", CanonicalURL: delivery},
				},
			}}})
			st.setSeen(pre.ID, reference, removed, delivery)
			s.todos.mu.Lock()
			current := s.todos.todos[pre.ID]
			current.PRURL, current.PRs = delivery, []string{reference, removed}
			current.PRStatus = &TodoPRStatus{URL: delivery, State: "merged", CheckedAt: time.Now().UTC()}
			current.OtherPRs = []TodoPRStatus{{URL: removed, State: "merged"}, {URL: reference, State: "merged"}}
			s.todos.mu.Unlock()
			summary, err = s.ReconcileTodoBlockers(ctx, pre.ID)
			if err != nil || len(summary.ResolvedIDs) != 1 {
				t.Fatalf("genuine delivery did not resolve blocker: %+v, %v", summary, err)
			}
			prereqs, ready, err := s.checkTodoAfterReady(ctx, dep)
			if err != nil || !ready || len(prereqs) != 1 || !slices.Equal(prereqs[0].MergedPRs, []string{delivery}) {
				t.Fatalf("delivery readiness evidence = %+v, %v, %v; want only %s", prereqs, ready, err, delivery)
			}
			if got := s.collectUpstreamPRURLs(ctx, dep.ID, nil); !slices.Equal(got, []string{delivery}) {
				t.Fatalf("upstream display URLs = %v, want only delivery", got)
			}

			doneAt := time.Now().UTC()
			s.todos.mu.Lock()
			s.todos.todos[pre.ID].DoneAt = &doneAt
			s.todos.mu.Unlock()
			prereq, satisfied, err := s.prerequisiteSatisfied(ctx, todoNow(s, pre.ID), false, v2)
			if err != nil || !satisfied || !slices.Equal(prereq.MergedPRs, []string{delivery}) {
				t.Fatalf("completed prerequisite display = %+v, %v, %v; want only delivery", prereq, satisfied, err)
			}
		})
	}
}

func TestPRLifecycleDemotionReopensOnlyEligibleSatisfiedDependents(t *testing.T) {
	ctx := t.Context()
	const delivery = "https://github.com/example/app/pull/621"
	st := newPRLifecycleStore()
	s, _ := newTodoReadyService(t, st)
	root := createRequestAndPiece(t, s, "conv1", "request", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "open prerequisite", "", root.ID, nil)
	newDependent := func(title string) Todo {
		return createRequestAndPiece(t, s, "conv1", title, "", root.ID, []string{pre.ID})
	}
	dep := newDependent("idle dependent")
	started := newDependent("started dependent")
	finished := newDependent("finished dependent")
	if err := s.linkTodoAgent(ctx, started.ID, "box", "started-agent", "working", "/work/app", "claude"); err != nil {
		t.Fatal(err)
	}
	doneAt := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[finished.ID].DoneAt = &doneAt
	s.todos.todos[pre.ID].PRURL = delivery
	s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{URL: delivery, State: "merged", CheckedAt: doneAt}
	s.todos.mu.Unlock()
	st.setRepo(pre.ID, repository.TaskSet{Revision: 1, Repositories: []repository.TaskRepository{{
		RepoID: "repo_1", Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: delivery}},
	}}})
	st.setSeen(pre.ID, delivery)
	for _, candidate := range []Todo{dep, started, finished} {
		rows, err := st.ListTodoBlockersByTodo(ctx, candidate.ID)
		if err != nil || len(rows) != 1 {
			t.Fatalf("blockers for %s = %+v, %v", candidate.ID, rows, err)
		}
		if _, err := st.ResolveTodoBlocker(ctx, rows[0].ID, doneAt); err != nil {
			t.Fatal(err)
		}
	}
	s.todoReadyTold(ctx, []superviseSignal{{Todo: dep.ID, Kind: sigTodoReady, Key: todoReadyKey(dep), To: "conv1"}})
	if recorded, err := s.todoReadyWakeRecorded(ctx, dep.ID, todoReadyKey(dep)); err != nil || !recorded {
		t.Fatalf("seed readiness marker = %v, %v", recorded, err)
	}
	set, err := st.TodoRepositories(ctx, pre.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.setTodoRepositoryLinks(ctx, pre.ID, "repo_1", repository.LinksInput{ExpectedRevision: &set.Revision, Links: []repository.LinkInput{{URL: delivery, Role: repository.LinkRoleReference}}}); err != nil {
		t.Fatal(err)
	}

	rows, err := st.ListTodoBlockersByTodo(ctx, dep.ID)
	if err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateActive || rows[0].EdgeEpoch != 2 || rows[0].ResolvedAt != nil || rows[0].ObservedAt != nil || rows[0].WakePending {
		t.Fatalf("idle dependent blocker = %+v, %v; want active epoch 2 with no old observation", rows, err)
	}
	for _, candidate := range []Todo{started, finished} {
		rows, err := st.ListTodoBlockersByTodo(ctx, candidate.ID)
		if err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateSatisfied || rows[0].EdgeEpoch != 1 {
			t.Fatalf("%s blocker changed: %+v, %v", candidate.Title, rows, err)
		}
	}
	if recorded, err := s.todoReadyWakeRecorded(ctx, dep.ID, todoReadyKey(dep)); err != nil || recorded {
		t.Fatalf("old readiness marker survived demotion: %v, %v", recorded, err)
	}
	if prereqs, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("demoted prerequisite released dependent: %+v, %v, %v", prereqs, ready, err)
	}
	if got := todoNow(s, pre.ID); got.DoneAt != nil {
		t.Fatalf("demotion completed the prerequisite: %+v", got)
	}
}

func TestPRLifecycleCompletedPrerequisiteKeepsSatisfiedDependents(t *testing.T) {
	ctx := t.Context()
	const delivery = "https://github.com/example/app/pull/622"
	st := newPRLifecycleStore()
	s, _ := newTodoReadyService(t, st)
	root := createRequestAndPiece(t, s, "conv1", "request", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "completed prerequisite", "", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "dependent", "", root.ID, []string{pre.ID})
	doneAt := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].DoneAt = &doneAt
	s.todos.todos[pre.ID].PRURL = delivery
	s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{URL: delivery, State: "merged", CheckedAt: doneAt}
	s.todos.mu.Unlock()
	st.setRepo(pre.ID, repository.TaskSet{Revision: 1, Repositories: []repository.TaskRepository{{
		RepoID: "repo_1", Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: delivery}},
	}}})
	rows, err := st.ListTodoBlockersByTodo(ctx, dep.ID)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := st.ResolveTodoBlocker(ctx, rows[0].ID, doneAt); err != nil {
		t.Fatal(err)
	}
	set, err := st.TodoRepositories(ctx, pre.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.setTodoRepositoryLinks(ctx, pre.ID, "repo_1", repository.LinksInput{ExpectedRevision: &set.Revision, Links: []repository.LinkInput{{URL: delivery, Role: repository.LinkRoleReference}}}); err != nil {
		t.Fatal(err)
	}
	rows, err = st.ListTodoBlockersByTodo(ctx, dep.ID)
	if err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateSatisfied || rows[0].EdgeEpoch != 1 {
		t.Fatalf("completed prerequisite's dependent was reopened: %+v, %v", rows, err)
	}
	if !strings.Contains(todoNow(s, pre.ID).DoneAt.String(), doneAt.String()) {
		t.Fatal("completed prerequisite lifecycle changed")
	}
}
