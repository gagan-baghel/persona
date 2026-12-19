package repomirrors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/wireids"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

type fakeHost struct {
	*platformtest.FakeBase
}

func (fakeHost) ManagerIdentity() string { return "manager-test" }

func (fakeHost) MirrorSource(_ context.Context, repo string) (repository.Identity, string, error) {
	url := "https://github.com/example/" + repo
	id, err := repository.Parse(url, "")
	return id, url, err
}

func (fakeHost) WriteRepositoryError(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusNotFound)
}

type routePorts struct {
	mux *http.ServeMux
	t   *testing.T
}

func (p routePorts) Install(r seam.Route) { r.Accept(p) }
func (p routePorts) VisitRoute(pattern string, serve http.HandlerFunc) {
	p.mux.HandleFunc(pattern, serve)
}
func (p routePorts) Full(r *http.Request) bool                   { return requestrole.Full(r) }
func (p routePorts) Write(w http.ResponseWriter, err, bad error) { http.Error(w, bad.Error(), 400) }
func (p routePorts) Report(_ *http.Request, d defect.Defect)     { p.t.Errorf("route defect: %v", d) }

func mirrorMux(t *testing.T, c *Component) *http.ServeMux {
	mux := http.NewServeMux()
	p := routePorts{mux: mux, t: t}
	reg := seam.NewRegistry(p, p, p, p)
	reg.Register(c)
	reg.Seal()
	return mux
}

func mirrorRequest(h http.Handler, role, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func newTestHost(t *testing.T, st *memRepoMirrorStore) fakeHost {
	base := platformtest.NewBase(t)
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "dev1", Online: true})
	return fakeHost{base}
}

type memRepoMirrorStore struct {
	platformtest.MemStore
	mmu           sync.Mutex
	mirrors       map[string]repository.RepoMirrorRecord
	enrollmentErr error
}

func newMemRepoMirrorStore() *memRepoMirrorStore {
	return &memRepoMirrorStore{
		mirrors: map[string]repository.RepoMirrorRecord{},
	}
}

func mirrorKey(machineID, repoID string) string { return machineID + "\x00" + repoID }

func (m *memRepoMirrorStore) RepoMirror(_ context.Context, machineID, repoID string) (*repository.RepoMirrorRecord, error) {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	rec, ok := m.mirrors[mirrorKey(machineID, repoID)]
	if !ok {
		return nil, nil
	}
	cp := rec
	return &cp, nil
}

func (m *memRepoMirrorStore) ListRepoMirrors(_ context.Context, machineID, repoID string) ([]repository.RepoMirrorRecord, error) {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	out := []repository.RepoMirrorRecord{}
	for _, rec := range m.mirrors {
		if machineID != "" && rec.MachineID.String() != machineID {
			continue
		}
		if repoID != "" && string(rec.RepoID) != repoID {
			continue
		}
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b repository.RepoMirrorRecord) int {
		if a.MachineID != b.MachineID {
			return strings.Compare(a.MachineID.String(), b.MachineID.String())
		}
		return strings.Compare(string(a.RepoID), string(b.RepoID))
	})
	return out, nil
}

func (m *memRepoMirrorStore) CreateOnDemandRepoMirror(_ context.Context, machineID, repoID string, policy repository.RepoMirrorDefaultPolicy, now time.Time) (*repository.RepoMirrorRecord, error) {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	if m.enrollmentErr != nil {
		return nil, m.enrollmentErr
	}
	key := mirrorKey(machineID, repoID)
	rec, ok := m.mirrors[key]
	if !ok {
		rec = repository.RepoMirrorRecord{
			MachineID:           wireids.MachineID(machineID),
			RepoID:              repository.RepositoryID(repoID),
			Enabled:             true,
			AutoSync:            policy.Mode == repository.RepoMirrorAutoSync,
			SyncIntervalMinutes: policy.SyncIntervalMinutes,
			UpdatedAt:           now,
		}
		if rec.AutoSync {
			rec.NextSyncAt = now.Add(time.Duration(policy.SyncIntervalMinutes) * time.Minute)
		}
		m.mirrors[key] = rec
	}
	return &rec, nil
}

func (m *memRepoMirrorStore) ListDueAutoSyncRepoMirrors(_ context.Context, now time.Time) ([]repository.RepoMirrorRecord, error) {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	out := []repository.RepoMirrorRecord{}
	for _, rec := range m.mirrors {
		if !rec.Enabled || !rec.AutoSync {
			continue
		}
		if rec.NextSyncAt.IsZero() || !rec.NextSyncAt.After(now) {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (m *memRepoMirrorStore) UpsertRepoMirrorConfig(_ context.Context, cfg repository.RepoMirrorRecord) (repository.RepoMirrorRecord, error) {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	key := mirrorKey(cfg.MachineID.String(), string(cfg.RepoID))
	existing, ok := m.mirrors[key]
	if ok {
		existing.Enabled = cfg.Enabled
		existing.AutoSync = cfg.AutoSync
		existing.ManualOnly = cfg.ManualOnly
		existing.SyncIntervalMinutes = cfg.SyncIntervalMinutes
		existing.NextSyncAt = cfg.NextSyncAt
		if !cfg.Enabled || !cfg.AutoSync {
			existing.ConsecutiveFailures = 0
		}
		existing.UpdatedAt = nextVersion(cfg.UpdatedAt, existing.UpdatedAt)
		m.mirrors[key] = existing
		return existing, nil
	}
	m.mirrors[key] = cfg
	return cfg, nil
}

func (m *memRepoMirrorStore) SaveRepoMirrorSyncResult(_ context.Context, machineID, repoID string, res repository.RepoMirrorSyncUpdate) error {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	key := mirrorKey(machineID, repoID)
	rec, ok := m.mirrors[key]
	if !ok || !rec.Enabled || !rec.UpdatedAt.Equal(res.ExpectedUpdatedAt) {
		return nil
	}
	if res.LastSyncedAt != nil {
		rec.LastSyncedAt = res.LastSyncedAt.UTC()
	}
	if res.LastHeadCommit != "" {
		rec.LastHeadCommit = res.LastHeadCommit
	}
	if res.LastDefaultRef != "" {
		rec.LastDefaultRef = res.LastDefaultRef
	}
	rec.LastError = res.LastError
	if res.HasDiskBytes {
		rec.DiskBytes = res.DiskBytes
	}
	rec.ConsecutiveFailures = res.ConsecutiveFailures
	rec.NextSyncAt = time.Time{}
	if res.NextSyncAt != nil {
		rec.NextSyncAt = *res.NextSyncAt
	}
	rec.UpdatedAt = nextVersion(res.UpdatedAt, rec.UpdatedAt)
	m.mirrors[key] = rec
	return nil
}

func (m *memRepoMirrorStore) DeleteRepoMirror(_ context.Context, machineID, repoID string) error {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	delete(m.mirrors, mirrorKey(machineID, repoID))
	return nil
}

func (m *memRepoMirrorStore) DisableRepoMirror(_ context.Context, machineID, repoID string, now time.Time) error {
	m.mmu.Lock()
	defer m.mmu.Unlock()
	key := mirrorKey(machineID, repoID)
	old := m.mirrors[key]
	interval, _ := repository.NormalizeMirrorSyncIntervalMinutes(old.SyncIntervalMinutes)
	m.mirrors[key] = repository.RepoMirrorRecord{
		MachineID: wireids.MachineID(machineID), RepoID: repository.RepositoryID(repoID),
		SyncIntervalMinutes: interval, UpdatedAt: nextVersion(now, old.UpdatedAt),
	}
	return nil
}

func nextVersion(now, old time.Time) time.Time {
	if !now.After(old) {
		return old.Add(time.Microsecond)
	}
	return now
}

func TestRepoMirrorHTTPRoutesValidationAndLifecycle(t *testing.T) {
	st := newMemRepoMirrorStore()

	var ensureCalls, removeCalls int
	now := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	host := newTestHost(t, st)
	host.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		switch method {
		case repository.MethodRepoMirrorEnsure:
			ensureCalls++
			t0 := now
			return repository.MirrorInfo{
				RepoID:       "repo_web",
				Path:         "/home/example/.persona/repos/repo_web.git",
				Exists:       true,
				CloneURL:     "https://github.com/example/web",
				DefaultRef:   "refs/heads/main",
				HeadCommit:   strings.Repeat("a", 40),
				LastSyncedAt: t0,
				DiskBytes:    4096,
				Fetched:      true,
			}, nil
		case repository.MethodRepoMirrorRemove:
			removeCalls++
			return repository.MirrorRemoveResponse{RepoID: "repo_web", Removed: true, FreedBytes: 4096}, nil
		default:
			return nil, errors.New("unexpected method " + method)
		}
	})
	c := New(host)
	c.now = func() time.Time { return now }
	c.jitter = func(time.Duration) time.Duration { return 0 }

	mux := mirrorMux(t, c)

	// 1. Default unconfigured GET returns enabled=false, auto_sync=false.
	w := mirrorRequest(mux, "", http.MethodGet, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", "")
	if w.Code != 200 {
		t.Fatalf("GET default: %d %s", w.Code, w.Body)
	}
	var got struct{ Mirror repository.RepoMirrorRecord }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Mirror.Enabled || got.Mirror.AutoSync ||
		got.Mirror.MachineID != wireids.MachineID("dev1") || got.Mirror.RepoID != repository.RepositoryID("repo_web") {
		t.Fatalf("expected default disabled mirror: %+v (%v)", got, err)
	}

	// 2. Reject auto_sync=true when enabled=false, out-of-range interval, and read-only role.
	if w := mirrorRequest(mux, "", http.MethodPut, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", `{"enabled":false,"auto_sync":true}`); w.Code != 400 {
		t.Fatalf("expected 400 for auto_sync without enabled, got %d %s", w.Code, w.Body)
	}
	if w := mirrorRequest(mux, "", http.MethodPut, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", `{"enabled":true,"auto_sync":true,"sync_interval_minutes":5}`); w.Code != 400 {
		t.Fatalf("expected 400 for interval < 15, got %d %s", w.Code, w.Body)
	}
	if w := mirrorRequest(mux, "read", http.MethodPut, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", `{"enabled":true,"auto_sync":false}`); w.Code != 403 {
		t.Fatalf("expected 403 for read-only role, got %d %s", w.Code, w.Body)
	}

	// 3. Enable mirror (auto_sync=false), reject malformed sync payloads, and run explicit sync.
	w = mirrorRequest(mux, "", http.MethodPut, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", `{"enabled":true,"auto_sync":false,"sync_interval_minutes":30}`)
	if w.Code != 200 {
		t.Fatalf("PUT enable: %d %s", w.Code, w.Body)
	}
	for _, badBody := range []string{
		`{"force":true} garbage`,
		`{"force":true}{}`,
		`{"force":true,"extra":1}`,
		`not-json`,
	} {
		if w := mirrorRequest(mux, "", http.MethodPost, "/api/v1/assistant/repositories/repo_web/mirrors/dev1/sync", badBody); w.Code != 400 || ensureCalls != 0 {
			t.Fatalf("POST sync bad body %q: code=%d calls=%d body=%s", badBody, w.Code, ensureCalls, w.Body)
		}
	}
	// Empty body is valid and triggers a normal TTL sync.
	if w := mirrorRequest(mux, "", http.MethodPost, "/api/v1/assistant/repositories/repo_web/mirrors/dev1/sync", ""); w.Code != 200 || ensureCalls != 1 {
		t.Fatalf("POST sync empty body: %d calls=%d %s", w.Code, ensureCalls, w.Body)
	}
	w = mirrorRequest(mux, "", http.MethodPost, "/api/v1/assistant/repositories/repo_web/mirrors/dev1/sync", `{"force":true}`)
	if w.Code != 200 || ensureCalls != 2 {
		t.Fatalf("POST sync: %d calls=%d %s", w.Code, ensureCalls, w.Body)
	}
	var synced struct {
		Mirror repository.RepoMirrorRecord
		Live   repository.MirrorInfo
	}
	if err := json.Unmarshal(w.Body.Bytes(), &synced); err != nil || synced.Mirror.LastHeadCommit != strings.Repeat("a", 40) || synced.Mirror.DiskBytes != 4096 {
		t.Fatalf("unexpected sync payload: %+v (%v)", synced, err)
	}

	// 4. List mirrors returns the configured row.
	w = mirrorRequest(mux, "", http.MethodGet, "/api/v1/assistant/repositories/mirrors?machine_id=dev1", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "repo_web") {
		t.Fatalf("GET list: %d %s", w.Code, w.Body)
	}

	// 5. Delete removes on Node and clears Manager persistence.
	w = mirrorRequest(mux, "", http.MethodDelete, "/api/v1/assistant/repositories/repo_web/mirrors/dev1", "")
	if w.Code != 200 || removeCalls != 1 {
		t.Fatalf("DELETE: %d removeCalls=%d %s", w.Code, removeCalls, w.Body)
	}
	rec, _ := st.RepoMirror(t.Context(), "dev1", "repo_web")
	if rec != nil {
		t.Fatalf("expected persisted mirror deleted, got %+v", rec)
	}
}

func TestRepoMirrorPeriodicSyncZeroTrafficWhenDisabledAndBackoffOnFailure(t *testing.T) {
	st := newMemRepoMirrorStore()

	var ensureCalls int
	var failNext bool
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	host := newTestHost(t, st)
	host.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		if method != repository.MethodRepoMirrorEnsure {
			return nil, errors.New("unexpected method")
		}
		ensureCalls++
		if failNext {
			return nil, errors.New("network timeout")
		}
		t0 := now
		return repository.MirrorInfo{
			RepoID:       "repo_web",
			Exists:       true,
			HeadCommit:   strings.Repeat("b", 40),
			DefaultRef:   "refs/heads/main",
			LastSyncedAt: t0,
			DiskBytes:    1024,
			Fetched:      true,
		}, nil
	})
	c := New(host)
	c.now = func() time.Time { return now }
	c.jitter = func(base time.Duration) time.Duration { return base / 10 } // deterministic +10% jitter

	// 1. Enabled mirror with auto_sync=false generates zero background RPCs.
	if _, err := st.UpsertRepoMirrorConfig(t.Context(), repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_web",
		Enabled:             true,
		AutoSync:            false,
		SyncIntervalMinutes: 30,
		UpdatedAt:           now,
	}); err != nil {
		t.Fatal(err)
	}
	if next := c.runRepoMirrorSyncPass(t.Context()); !next.IsZero() || ensureCalls != 0 {
		t.Fatalf("expected zero traffic when auto_sync=false: next=%v calls=%d", next, ensureCalls)
	}

	// 2. Enable auto_sync -> due immediately; fail twice to verify exponential backoff.
	dueNow := now
	if _, err := st.UpsertRepoMirrorConfig(t.Context(), repository.RepoMirrorRecord{
		MachineID:           "dev1",
		RepoID:              "repo_web",
		Enabled:             true,
		AutoSync:            true,
		SyncIntervalMinutes: 30,
		NextSyncAt:          dueNow,
		UpdatedAt:           now,
	}); err != nil {
		t.Fatal(err)
	}

	failNext = true
	next1 := c.runRepoMirrorSyncPass(t.Context())
	// 1st failure: base 30m * 2^0 + 10% jitter = 33m.
	if ensureCalls != 1 || next1.Sub(now) != 33*time.Minute {
		t.Fatalf("1st failure backoff: calls=%d delay=%v", ensureCalls, next1.Sub(now))
	}
	rec, _ := st.RepoMirror(t.Context(), "dev1", "repo_web")
	if rec.ConsecutiveFailures != 1 || rec.LastError == "" {
		t.Fatalf("expected failure recorded: %+v", rec)
	}

	// Advance clock to next1 -> 2nd failure: base 30m * 2^1 + 10% jitter = 66m.
	now = next1
	next2 := c.runRepoMirrorSyncPass(t.Context())
	if ensureCalls != 2 || next2.Sub(now) != 66*time.Minute {
		t.Fatalf("2nd failure backoff: calls=%d delay=%v", ensureCalls, next2.Sub(now))
	}

	// Advance clock to next2 -> recovery resets consecutive_failures to 0 and schedules base+jitter (33m).
	now = next2
	failNext = false
	next3 := c.runRepoMirrorSyncPass(t.Context())
	if ensureCalls != 3 || next3.Sub(now) != 33*time.Minute {
		t.Fatalf("recovery schedule: calls=%d delay=%v", ensureCalls, next3.Sub(now))
	}
	rec, _ = st.RepoMirror(t.Context(), "dev1", "repo_web")
	if rec.ConsecutiveFailures != 0 || rec.LastError != "" || rec.LastHeadCommit != strings.Repeat("b", 40) {
		t.Fatalf("expected clean recovery state: %+v", rec)
	}
}

func workspaceRequest(repos ...repository.PreparationRepository) taskworkspace.Request {
	return taskworkspace.Request{Plan: workspacenaming.Plan{Source: workspacenaming.Source{
		MachineID:    "dev1",
		Repositories: repository.PreparationSnapshot{Repositories: repos},
	}}}
}

func registeredRepo(id string) repository.PreparationRepository {
	return repository.PreparationRepository{RepoID: id, SourceSnapshot: repository.SourceSnapshot{CatalogRevision: 1}}
}

func TestPrepareWorkspaceDoesNotEnrollLocalOrLinkOnlyRepositories(t *testing.T) {
	st := newMemRepoMirrorStore()
	c := New(newTestHost(t, st))
	req := workspaceRequest(
		repository.PreparationRepository{RepoID: "local", Local: &repository.LocalCheckout{}},
		repository.PreparationRepository{RepoID: "linked_example"},
		registeredRepo("invalid/id"),
	)
	_, err := c.PrepareWorkspace(t.Context(), req, true, func(_ context.Context, sent taskworkspace.Request) (taskworkspace.Record, error) {
		if len(sent.MirrorRepos)+len(sent.MirrorCacheOnlyRepos) != 0 {
			t.Fatalf("unexpected mirror hints: %+v", sent)
		}
		return taskworkspace.Record{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if mirrors, err := st.ListRepoMirrors(t.Context(), "dev1", ""); err != nil || len(mirrors) != 0 {
		t.Fatalf("unexpected saved mirrors: %+v, %v", mirrors, err)
	}
}

func TestPrepareWorkspacePreEnsuresMirrorsForLegacyNode(t *testing.T) {
	st := newMemRepoMirrorStore()
	host := newTestHost(t, st)
	c := New(host)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	const ready, unavailable = "repo_web", "repo_api"
	var ensures []repository.RepositoryID
	host.HandleCalls(func(ctx context.Context, device, method string, raw any) (any, error) {
		in, ok := raw.(repository.MirrorEnsureRequest)
		if !ok || method != repository.MethodRepoMirrorEnsure || device != "dev1" {
			t.Fatalf("unexpected Node call: %s %s %+v", device, method, raw)
		}
		if in.TTLSeconds != repository.DefaultMirrorFetchTTLSeconds || in.Force {
			t.Fatalf("unexpected legacy ensure request: %+v", in)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > repository.MirrorEnsureTimeout ||
			time.Until(deadline) < repository.MirrorEnsureTimeout-time.Second {
			t.Fatalf("legacy ensure deadline = %v, want %v", time.Until(deadline), repository.MirrorEnsureTimeout)
		}
		ensures = append(ensures, in.RepoID)
		if in.RepoID == unavailable {
			return nil, context.DeadlineExceeded
		}
		return repository.MirrorInfo{RepoID: in.RepoID, Exists: true, Fetched: true, LastSyncedAt: now}, nil
	})

	req := workspaceRequest(registeredRepo(ready), registeredRepo(unavailable))
	prepares := 0
	_, err := c.PrepareWorkspace(t.Context(), req, false, func(_ context.Context, sent taskworkspace.Request) (taskworkspace.Record, error) {
		prepares++
		if !slices.Equal(ensures, []repository.RepositoryID{ready, unavailable}) {
			t.Fatalf("legacy prepare ran before its separate mirror ensures: %v", ensures)
		}
		if sent.InlineMirrorRefresh || !slices.Equal(sent.MirrorRepos, []string{ready}) || len(sent.MirrorCacheOnlyRepos) != 0 {
			t.Fatalf("legacy prepare must hint only the ready mirror: %+v", sent)
		}
		if got, want := sent.PrepareTimeout(), taskworkspace.PrepareTimeout(2); got != want {
			t.Fatalf("legacy prepare timeout = %v, want %v", got, want)
		}
		rec, err := st.RepoMirror(t.Context(), "dev1", ready)
		if err != nil || rec == nil || !rec.LastSyncedAt.Equal(now) {
			t.Fatalf("legacy ensure result was not saved before prepare: %+v, %v", rec, err)
		}
		return taskworkspace.Record{State: "ready"}, nil
	})
	if err != nil || prepares != 1 {
		t.Fatalf("legacy prepare calls = %d, error = %v", prepares, err)
	}
}

func TestPrepareWorkspaceMirrorsStopsOnCallerCancellation(t *testing.T) {
	st := newMemRepoMirrorStore()
	c := New(newTestHost(t, st))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := workspaceRequest(registeredRepo("repo_web"), registeredRepo("repo_api"))
	_, err := c.PrepareWorkspace(ctx, req, true, func(context.Context, taskworkspace.Request) (taskworkspace.Record, error) {
		t.Fatal("prepare was called after cancellation")
		return taskworkspace.Record{}, nil
	})
	if err == nil {
		t.Fatal("preparation after cancellation returned success")
	}
	if mirrors, err := st.ListRepoMirrors(t.Context(), "dev1", ""); err != nil || len(mirrors) != 0 {
		t.Fatalf("enrolled repositories after cancellation: %+v (%v)", mirrors, err)
	}
}

func TestPrepareWorkspaceRefreshPreservesAutoSyncSchedule(t *testing.T) {
	st := newMemRepoMirrorStore()
	host := newTestHost(t, st)
	c := New(host)
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	baseTime := now
	c.now = func() time.Time { return now }
	c.jitter = func(time.Duration) time.Duration { return 0 }
	scheduledNext := now.Add(15 * time.Minute)
	if _, err := st.UpsertRepoMirrorConfig(t.Context(), repository.RepoMirrorRecord{
		MachineID: "dev1", RepoID: "repo_web", Enabled: true, AutoSync: true, SyncIntervalMinutes: 15,
		NextSyncAt: scheduledNext, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	info := repository.MirrorInfo{RepoID: "repo_web", Exists: true, Fetched: true, LastSyncedAt: now,
		HeadCommit: strings.Repeat("a", 40), DefaultRef: "refs/heads/main", DiskBytes: 4096}
	var ensureCalls, prepares int
	host.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		if method != repository.MethodRepoMirrorEnsure {
			t.Fatalf("unexpected RPC: %s", method)
		}
		ensureCalls++
		return info, nil
	})
	req := workspaceRequest(registeredRepo("repo_web"))
	prepare := func() {
		t.Helper()
		result, err := c.PrepareWorkspace(t.Context(), req, true, func(_ context.Context, sent taskworkspace.Request) (taskworkspace.Record, error) {
			prepares++
			if !slices.Equal(sent.MirrorRepos, []string{"repo_web"}) {
				t.Fatalf("refresh hints = %+v", sent.MirrorRepos)
			}
			return taskworkspace.Record{MirrorSyncResults: []repository.MirrorInfo{info}}, nil
		})
		if err != nil || len(result.MirrorSyncResults) != 0 {
			t.Fatalf("prepare result = %+v, %v", result, err)
		}
		got, err := st.RepoMirror(t.Context(), "dev1", "repo_web")
		if err != nil || got == nil || !got.NextSyncAt.Equal(scheduledNext) ||
			got.LastHeadCommit != info.HeadCommit || !got.LastSyncedAt.Equal(info.LastSyncedAt.Truncate(time.Microsecond)) || got.DiskBytes != 4096 {
			t.Fatalf("foreground sync changed schedule or lost status: %+v, %v", got, err)
		}
	}
	prepare()
	now = baseTime.Add(2 * time.Minute)
	info.Fetched, info.SkippedReason, info.DiskBytes = false, "ttl_fresh", 0
	// Postgres keeps microseconds while the Node reports nanoseconds.
	info.LastSyncedAt = baseTime.Add(321 * time.Nanosecond)
	prepare()
	row, err := st.RepoMirror(t.Context(), "dev1", "repo_web")
	if err != nil || row == nil || !row.UpdatedAt.Equal(baseTime.Add(time.Microsecond)) {
		t.Fatalf("TTL hit wrote another observation: %+v, %v", row, err)
	}
	now = baseTime.Add(8 * time.Minute)
	info.Fetched, info.SkippedReason, info.LastSyncedAt, info.HeadCommit = true, "", now, strings.Repeat("b", 40)
	prepare()
	if ensureCalls != 0 || prepares != 3 {
		t.Fatalf("workspace sent %d standalone ensures in %d prepares", ensureCalls, prepares)
	}
	now = scheduledNext
	info.LastSyncedAt = now
	next := c.runRepoMirrorSyncPass(t.Context())
	if ensureCalls != 1 || !next.Equal(scheduledNext.Add(15*time.Minute)) {
		t.Fatalf("periodic sync: calls = %d, next = %v", ensureCalls, next)
	}
}
