//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
)

// prLifecycleStore drives the real Service with repository links, removal receipts,
// blockers, and post-closure subscriptions in memory.
type prLifecycleStore struct {
	*memBlockerStore
	repoMu      sync.Mutex
	repos       map[string]repository.TaskSet
	seen        map[string][]string
	repoErr     error
	receiptsErr error
	followups   map[string]repository.PRFollowup
	followupSeq int
}

func newPRLifecycleStore() *prLifecycleStore {
	return &prLifecycleStore{
		memBlockerStore: newMemBlockerStore(),
		repos:           map[string]repository.TaskSet{},
		seen:            map[string][]string{},
		followups:       map[string]repository.PRFollowup{},
	}
}

// prLifecycleReloadStore supplies the durable todo rows needed to exercise the inventory-loading window after restart.
// The embedded interface keeps unrelated DB capabilities out of this focused fixture; inventory loading calls only the
// five read methods below before consulting the shared settings, repository, and follow-up state.
type prLifecycleReloadStore struct {
	*prLifecycleStore
	todoStore
	rows []db.TodoRow
}

func (m *prLifecycleReloadStore) ListTodos(context.Context) ([]db.TodoRow, error) {
	return slices.Clone(m.rows), nil
}
func (m *prLifecycleReloadStore) ListAllTodoSpaces(context.Context) ([]db.TodoSpaceRow, error) {
	return nil, nil
}
func (m *prLifecycleReloadStore) ListAllTodoAgents(context.Context) ([]db.TodoAgentRow, error) {
	return nil, nil
}
func (m *prLifecycleReloadStore) ListTodoThreads(context.Context) (map[string]db.TodoThread, error) {
	return nil, nil
}
func (m *prLifecycleReloadStore) ListTodoSources(context.Context) (map[string]db.TodoSource, error) {
	return nil, nil
}

func (m *prLifecycleStore) TodoRepositories(_ context.Context, id string) (repository.TaskSet, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	if m.repoErr != nil {
		return repository.TaskSet{}, m.repoErr
	}
	if set, ok := m.repos[id]; ok {
		return set, nil
	}
	return repository.TaskSet{SchemaVersion: 1, TodoID: id, Repositories: []repository.TaskRepository{}}, nil
}

func (m *prLifecycleStore) TodoRepositoryLinkReceipts(_ context.Context, id string) ([]string, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	if m.receiptsErr != nil {
		return nil, m.receiptsErr
	}
	return slices.Clone(m.seen[id]), nil
}

func (m *prLifecycleStore) setRepo(id string, set repository.TaskSet) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	set.SchemaVersion, set.TodoID = 1, id
	m.repos[id] = set
}

func (m *prLifecycleStore) setSeen(id string, urls ...string) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	m.seen[id] = slices.Clone(urls)
}

func (m *prLifecycleStore) rememberLocked(id string, urls []string) {
	seen := m.seen[id]
	for _, raw := range urls {
		if !slices.Contains(seen, raw) {
			seen = append(seen, raw)
		}
	}
	m.seen[id] = seen
}

func (m *prLifecycleStore) CreateTodoWithRepositories(context.Context, db.TodoRow, repository.CreateBindings) error {
	return errors.New("not implemented")
}

func (m *prLifecycleStore) SetTodoRepositories(_ context.Context, id string, in repository.SetInput) (repository.TaskSet, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	cur := m.repos[id]
	cur.SchemaVersion, cur.TodoID = 1, id
	m.rememberLocked(id, repositoryURLsForLifecycle(cur.Repositories))
	rows, err := repository.Bind(cur.Repositories, in.Repositories, repository.Catalog{})
	if err != nil {
		return repository.TaskSet{}, err
	}
	cur.Repositories = rows
	cur.Revision++
	m.repos[id] = cur
	return cur, nil
}

func (m *prLifecycleStore) SetTodoRepositoryLinks(_ context.Context, id, repoID string, in repository.LinksInput) (repository.TaskSet, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	cur := m.repos[id]
	cur.SchemaVersion, cur.TodoID = 1, id
	m.rememberLocked(id, repositoryURLsForLifecycle(cur.Repositories))
	for i, row := range cur.Repositories {
		if row.RepoID != repoID {
			continue
		}
		links := make([]repository.TaskLink, 0, len(in.Links))
		for _, input := range in.Links {
			var link repository.TaskLink
			var err error
			if input.URL == "" && input.Resolved == nil {
				link, err = repository.NormalizeLink(row.SourceSnapshot.Identity, input)
			} else {
				_, link, err = repository.ParseTaskLinkInput(input)
			}
			if err != nil {
				return repository.TaskSet{}, err
			}
			links = append(links, link)
		}
		repository.ReconcileLinkEdits(row.Links, links, in.Links)
		cur.Repositories[i].Links = links
		cur.Revision++
		m.repos[id] = cur
		return cur, nil
	}
	return repository.TaskSet{}, repository.Problem("not_found")
}

func repositoryURLsForLifecycle(rows []repository.TaskRepository) []string {
	var out []string
	for _, row := range rows {
		for _, link := range row.Links {
			out = append(out, link.CanonicalURL)
		}
	}
	return out
}

func (m *prLifecycleStore) ImportTodoRepositoryLinks(ctx context.Context, id string, urls []string, source string) (repository.TaskSet, bool, error) {
	input := make([]repository.LinkInput, 0, len(urls))
	for _, raw := range urls {
		input = append(input, repository.LinkInput{URL: raw})
	}
	return m.ImportTodoRepositoryLinkDetails(ctx, id, input, source)
}

func (m *prLifecycleStore) ImportTodoRepositoryLinkDetails(_ context.Context, id string, input []repository.LinkInput, source string) (repository.TaskSet, bool, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	cur := m.repos[id]
	cur.SchemaVersion, cur.TodoID = 1, id
	saved := map[string]bool{}
	for _, row := range cur.Repositories {
		for _, link := range row.Links {
			saved[link.CanonicalURL] = true
		}
	}
	pending := make([]repository.LinkInput, 0, len(input))
	var canonical []string
	for _, in := range input {
		_, link, err := repository.ParseTaskLinkInput(in)
		if err != nil {
			return cur, false, err
		}
		if link.Kind == "pull_request" && in.Role == "" && source != "explicit" {
			if saved[link.CanonicalURL] {
				continue
			}
			in.Role = repository.LinkRoleReference
		}
		canonical = append(canonical, link.CanonicalURL)
		if source != "explicit" && in.Role != repository.LinkRoleDelivery && slices.Contains(m.seen[id], link.CanonicalURL) {
			continue
		}
		pending = append(pending, in)
	}
	provenance := repository.LinkProvenanceUnbound
	if source == "explicit" {
		provenance = repository.LinkProvenanceExplicit
	}
	rows, err := repository.MergeTaskLinkDetails(cur.Repositories, pending, repository.Catalog{}, provenance)
	if err != nil {
		return cur, false, err
	}
	cur.Repositories = rows
	cur.Revision++
	m.repos[id] = cur
	m.rememberLocked(id, canonical)
	return cur, true, nil
}

func (m *prLifecycleStore) UpsertPRFollowups(ctx context.Context, todoID, supervisor, origin string, prURLs []string, now time.Time) error {
	records := make([]repository.PRFollowup, 0, len(prURLs))
	for _, prURL := range prURLs {
		records = append(records, repository.PRFollowup{TodoID: todoID, PRURL: prURL, Supervisor: supervisor, Origin: origin, CreatedAt: now, WatchStatus: repository.PRFollowupWatchActive})
	}
	return m.UpsertPRFollowupRecords(ctx, records)
}

func (m *prLifecycleStore) UpsertPRFollowupRecords(_ context.Context, records []repository.PRFollowup) error {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	for _, record := range records {
		if record.ID == "" {
			m.followupSeq++
			record.ID = fmt.Sprintf("followup_%d", m.followupSeq)
		}
		if _, exists := m.followups[record.ID]; !exists {
			m.followups[record.ID] = record
		}
	}
	return nil
}

func (m *prLifecycleStore) ListPRFollowups(_ context.Context) ([]repository.PRFollowup, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	out := make([]repository.PRFollowup, 0, len(m.followups))
	for _, record := range m.followups {
		out = append(out, record)
	}
	slices.SortFunc(out, func(a, b repository.PRFollowup) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *prLifecycleStore) SavePRFollowupObservation(_ context.Context, record repository.PRFollowup) (bool, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	m.followups[record.ID] = record
	return true, nil
}

func (m *prLifecycleStore) SavePRFollowupWatchStatus(_ context.Context, id, status, reason string, updatedAt time.Time) (bool, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	record, ok := m.followups[id]
	if !ok {
		return false, nil
	}
	record.WatchStatus, record.WatchReason, record.WatchUpdatedAt = status, reason, &updatedAt
	m.followups[id] = record
	return true, nil
}

func (m *prLifecycleStore) DeletePRFollowup(_ context.Context, id string) error {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	delete(m.followups, id)
	return nil
}

func (m *prLifecycleStore) StalePRFollowups(_ context.Context, before time.Time) ([]repository.PRFollowup, error) {
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	var out []repository.PRFollowup
	for _, record := range m.followups {
		at := record.CreatedAt
		if record.LastObservedAt != nil {
			at = *record.LastObservedAt
		}
		if record.IsUnwatched() || at.Before(before) {
			out = append(out, record)
		}
	}
	slices.SortFunc(out, func(a, b repository.PRFollowup) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *prLifecycleStore) TodoBlockerDependents(_ context.Context, todoID string) ([]string, error) {
	m.bmu.Lock()
	defer m.bmu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, row := range m.blockers {
		if row.TargetRef == todoID && row.Kind == "todo_done" && row.State != db.TodoBlockerStateCancelled && !seen[row.TodoID] {
			seen[row.TodoID] = true
			out = append(out, row.TodoID)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (m *prLifecycleStore) ReopenSatisfiedTodoDoneDependents(_ context.Context, prerequisiteID string, dependents []string, at time.Time) ([]string, error) {
	m.bmu.Lock()
	defer m.bmu.Unlock()
	candidates := map[string]bool{}
	for _, id := range dependents {
		candidates[id] = true
	}
	var reopened []string
	for id, row := range m.blockers {
		if !candidates[row.TodoID] || row.TargetRef != prerequisiteID || row.Kind != "todo_done" || row.State != db.TodoBlockerStateSatisfied {
			continue
		}
		row.State = db.TodoBlockerStateActive
		row.EdgeEpoch++
		row.UpdatedAt = at
		row.ObservedAt, row.ResolvedAt, row.WakePending = nil, nil, false
		m.blockers[id] = row
		reopened = append(reopened, row.TodoID)
	}
	slices.Sort(reopened)
	return reopened, nil
}

func lifecycleLinks(set repository.TaskSet) map[string]repository.TaskLink {
	out := map[string]repository.TaskLink{}
	for _, row := range set.Repositories {
		for _, link := range row.Links {
			out[link.CanonicalURL] = link
		}
	}
	return out
}

func lifecycleClosedTask(t *testing.T, s *Service, prs ...string) Todo {
	t.Helper()
	todo, err := s.createPlainTodo(t.Context(), "closed delivery", "", db.TodoEdit{})
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range prs {
		s.setTaskStage(t.Context(), todo.ID, "review", pr)
	}
	doneAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	s.todos.mu.Lock()
	todo = *s.todos.todos[todo.ID]
	todo.DoneAt = &doneAt
	todo.DoneBy = db.DoneByReview
	todo.Supervision = &Supervision{Supervisor: fupSup}
	s.todos.todos[todo.ID] = &todo
	s.todos.mu.Unlock()
	return todo
}

func TestPRLifecycleAddRoles(t *testing.T) {
	ctx := t.Context()
	const (
		reference = "https://github.com/example/project/pull/501"
		delivery  = "https://github.com/example/project/pull/502"
		legacy    = "https://github.com/example/project/pull/503"
	)
	t.Run("top-level role reaches legacy urls", func(t *testing.T) {
		st := newPRLifecycleStore()
		s, _ := newQuietServiceOn(t, st)
		todo, err := s.createPlainTodo(ctx, "research links", "", db.TodoEdit{})
		if err != nil {
			t.Fatal(err)
		}
		args := fmt.Sprintf(`{"id":%q,"role":"reference","urls":[%q]}`, todo.ID, reference)
		if _, err := s.toolTodoRepositoryLinksAdd(ctx, "", "", "todo_repository_links_add", json.RawMessage(args)); err != nil {
			t.Fatalf("add reference through legacy urls: %v", err)
		}
		set, err := st.TodoRepositories(ctx, todo.ID)
		if err != nil {
			t.Fatal(err)
		}
		link := lifecycleLinks(set)[reference]
		if link.Role != repository.LinkRoleReference || link.Provenance != repository.LinkProvenanceUnbound {
			t.Fatalf("reference link = %+v, want reference with unbound provenance", link)
		}
	})

	t.Run("per-link role overrides batch default and omitted legacy role stays delivery", func(t *testing.T) {
		st := newPRLifecycleStore()
		s, _ := newQuietServiceOn(t, st)
		todo, err := s.createPlainTodo(ctx, "mixed links", "", db.TodoEdit{})
		if err != nil {
			t.Fatal(err)
		}
		args := fmt.Sprintf(`{"id":%q,"role":"reference","links":[{"url":%q},{"url":%q,"role":"delivery"}]}`, todo.ID, reference, delivery)
		if _, err := s.toolTodoRepositoryLinksAdd(ctx, "", "", "todo_repository_links_add", json.RawMessage(args)); err != nil {
			t.Fatalf("add mixed roles: %v", err)
		}
		legacyArgs := fmt.Sprintf(`{"id":%q,"urls":[%q]}`, todo.ID, legacy)
		if _, err := s.toolTodoRepositoryLinksAdd(ctx, "", "", "todo_repository_links_add", json.RawMessage(legacyArgs)); err != nil {
			t.Fatalf("add legacy URL without a role: %v", err)
		}
		set, err := st.TodoRepositories(ctx, todo.ID)
		if err != nil {
			t.Fatal(err)
		}
		links := lifecycleLinks(set)
		if links[reference].Role != repository.LinkRoleReference || links[delivery].Role != "" || links[legacy].Role != "" {
			t.Fatalf("mixed roles = %+v", links)
		}
	})

	for _, raw := range []string{
		`{"role":"other","urls":["https://github.com/example/project/pull/504"]}`,
		`{"links":[{"url":"https://github.com/example/project/pull/504","role":"other"}]}`,
	} {
		t.Run("invalid role "+raw, func(t *testing.T) {
			st := newPRLifecycleStore()
			s, _ := newQuietServiceOn(t, st)
			todo, err := s.createPlainTodo(ctx, "invalid role", "", db.TodoEdit{})
			if err != nil {
				t.Fatal(err)
			}
			var in map[string]any
			if err := json.Unmarshal([]byte(raw), &in); err != nil {
				t.Fatal(err)
			}
			in["id"] = todo.ID
			args, _ := json.Marshal(in)
			if _, err := s.toolTodoRepositoryLinksAdd(ctx, "", "", "todo_repository_links_add", args); !errors.Is(err, repository.Problem("invalid")) {
				t.Fatalf("invalid role error = %v, want task_repositories_invalid", err)
			}
			set, err := st.TodoRepositories(ctx, todo.ID)
			if err != nil || len(lifecycleLinks(set)) != 0 {
				t.Fatalf("invalid role wrote links: %+v, %v", set, err)
			}
		})
	}
}

func TestPRLifecycleDeliveryPRsExcludeRemoved(t *testing.T) {
	ctx := t.Context()
	st := newPRLifecycleStore()
	s, _ := newQuietServiceOn(t, st)
	const (
		reference = "https://github.com/example/project/pull/511"
		removed   = "https://github.com/example/project/pull/512"
		delivery  = "https://github.com/example/project/pull/513"
	)
	todo, err := s.createPlainTodo(ctx, "receipt normalization", "", db.TodoEdit{})
	if err != nil {
		t.Fatal(err)
	}
	todo.PRURL = removed
	todo.PRs = []string{reference, delivery}
	st.setRepo(todo.ID, repository.TaskSet{Repositories: []repository.TaskRepository{{
		RepoID: "repo_1",
		Links: []repository.TaskLink{
			{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference},
			{Kind: "pull_request", CanonicalURL: delivery},
		},
	}}})
	// Case and trailing slashes must not make a saved delivery look removed.
	st.setSeen(todo.ID, strings.ToUpper(delivery)+"/", removed)
	got, err := s.todoDeliveryPRs(ctx, todo)
	if err != nil || !slices.Equal(got, []string{delivery}) {
		t.Fatalf("delivery PRs = %v, %v; want only %s", got, err, delivery)
	}
	st.receiptsErr = errors.New("receipt store unavailable")
	if got, err := s.todoDeliveryPRs(ctx, todo); err == nil || got != nil {
		t.Fatalf("receipt failure became delivery evidence: %v, %v", got, err)
	}
}

func TestPRLifecycleFollowupsFilterReferencesAndRemoved(t *testing.T) {
	ctx := t.Context()
	const (
		reference = "https://github.com/o/r/pull/521"
		removed   = "https://github.com/o/r/pull/522"
		delivery  = "https://github.com/o/r/pull/523"
		merged    = "https://github.com/o/r/pull/524"
	)
	newFixture := func(t *testing.T) (*Service, *prLifecycleStore, Todo) {
		st := newPRLifecycleStore()
		s, _ := newQuietServiceOn(t, st)
		s.deploy.forge = &statusForge{status: TodoPRStatus{State: "open", HeadOID: "head-1", Conflicts: true}}
		todo := lifecycleClosedTask(t, s, reference, removed, delivery, merged)
		todo.PRStatus = &TodoPRStatus{URL: merged, State: "merged"}
		st.setRepo(todo.ID, repository.TaskSet{Repositories: []repository.TaskRepository{{
			RepoID: "repo_1",
			Links: []repository.TaskLink{
				{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference},
				{Kind: "pull_request", CanonicalURL: delivery},
				{Kind: "pull_request", CanonicalURL: merged},
			},
		}}})
		st.setSeen(todo.ID, reference, removed, delivery, merged)
		return s, st, todo
	}

	t.Run("creation follows only open delivery", func(t *testing.T) {
		s, st, todo := newFixture(t)
		s.createPRFollowups(ctx, todo)
		rows, err := st.ListPRFollowups(ctx)
		if err != nil || len(rows) != 1 || rows[0].PRURL != delivery {
			t.Fatalf("created follow-ups = %+v, %v; want only %s", rows, err, delivery)
		}
	})

	t.Run("sweep removes invalid subscriptions before notification", func(t *testing.T) {
		s, st, todo := newFixture(t)
		createdAt := time.Now().UTC().Add(-48 * time.Hour)
		if err := st.UpsertPRFollowups(ctx, todo.ID, fupSup, "conv_origin", []string{reference, removed, delivery}, createdAt); err != nil {
			t.Fatal(err)
		}
		s.sweepPRFollowups(ctx, time.Now().UTC())
		rows, err := st.ListPRFollowups(ctx)
		if err != nil || len(rows) != 1 || rows[0].PRURL != delivery {
			t.Fatalf("subscriptions after sweep = %+v, %v; want only delivery", rows, err)
		}
		if notices := keptFollowupNotices(s); len(notices) != 1 || !strings.Contains(notices[0], delivery) {
			t.Fatalf("follow-up notices = %v, want only delivery conflict", notices)
		}
		if stale := s.stalePRFollowups(ctx, time.Now().UTC()); len(stale) != 0 {
			t.Fatalf("freshly observed delivery is stale: %+v", stale)
		}
	})

	t.Run("stale briefing removes invalid subscriptions without polling", func(t *testing.T) {
		s, st, todo := newFixture(t)
		createdAt := time.Now().UTC().Add(-48 * time.Hour)
		if err := st.UpsertPRFollowups(ctx, todo.ID, fupSup, "conv_origin", []string{reference, removed, delivery}, createdAt); err != nil {
			t.Fatal(err)
		}
		forge := s.deploy.forge.(*statusForge)
		stale := s.stalePRFollowups(ctx, time.Now().UTC())
		if len(stale) != 1 || stale[0].PRURL != delivery {
			t.Fatalf("stale follow-ups = %+v; want only delivery", stale)
		}
		if forge.statusCalls != 0 {
			t.Fatalf("stale briefing polled the forge %d times", forge.statusCalls)
		}
		rows, err := st.ListPRFollowups(ctx)
		if err != nil || len(rows) != 1 || rows[0].PRURL != delivery {
			t.Fatalf("subscriptions after stale cleanup = %+v, %v; want only delivery", rows, err)
		}
	})

	t.Run("stale briefing loads todos before filtering", func(t *testing.T) {
		_, st, todo := newFixture(t)
		createdAt := time.Now().UTC().Add(-48 * time.Hour)
		if err := st.UpsertPRFollowups(ctx, todo.ID, fupSup, "conv_origin", []string{reference, removed, delivery}, createdAt); err != nil {
			t.Fatal(err)
		}
		reload := &prLifecycleReloadStore{prLifecycleStore: st, rows: []db.TodoRow{{
			ID: todo.ID, Title: todo.Title, DoneAt: todo.DoneAt, DoneBy: todo.DoneBy,
			CreatedAt: todo.CreatedAt, UpdatedAt: todo.UpdatedAt, Origin: todo.Origin,
		}}}
		restarted, _ := newQuietServiceOn(t, reload)
		restarted.todos.mu.Lock()
		restarted.todos.loaded = false
		restarted.todos.todos = nil
		restarted.todos.mu.Unlock()
		stale := restarted.stalePRFollowups(ctx, time.Now().UTC())
		if len(stale) != 1 || stale[0].PRURL != delivery {
			t.Fatalf("stale follow-ups before inventory load = %+v; want only delivery", stale)
		}
		rows, err := st.ListPRFollowups(ctx)
		if err != nil || len(rows) != 1 || rows[0].PRURL != delivery {
			t.Fatalf("subscriptions after reload = %+v, %v; want only delivery", rows, err)
		}
	})
}
