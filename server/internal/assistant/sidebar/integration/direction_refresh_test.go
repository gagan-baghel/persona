package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type refreshStore struct {
	*directionTreeStore
	pause   func()
	builds  atomic.Int64
	hookMu  sync.Mutex
	onBuild func(context.Context, int64)
}

func (s *refreshStore) setOnBuild(fn func(context.Context, int64)) {
	s.hookMu.Lock()
	s.onBuild = fn
	s.hookMu.Unlock()
}

func (s *refreshStore) ListTodoStates(ctx context.Context, _ []string) (map[string]db.TodoStateRow, error) {
	n := s.builds.Add(1)
	s.hookMu.Lock()
	fn := s.onBuild
	s.hookMu.Unlock()
	if fn != nil {
		fn(ctx, n)
	}
	return nil, nil
}

func (s *refreshStore) UpdateTodoAgentSnapshot(context.Context, string, string, string, string) error {
	return nil
}

func (s *refreshStore) PutSetting(ctx context.Context, key string, value any) error {
	if key == "launchers.health" && s.pause != nil {
		s.pause()
	}
	return s.directionTreeStore.PutSetting(ctx, key, value)
}

func newRefreshFixture(t testing.TB) (*assistant.Service, *inventory, *refreshStore, []proto.Session) {
	t.Helper()
	st := &refreshStore{directionTreeStore: &directionTreeStore{MemStore: &platformtest.MemStore{}}}
	if err := st.PutSetting(t.Context(), "assistant", assistant.Settings{MachineID: "box", Main: "main"}); err != nil {
		t.Fatal(err)
	}
	var rows []proto.Session
	now := time.Now()
	for i := range 16 {
		id := fmt.Sprintf("task-%d", i)
		st.todos = append(st.todos, db.TodoRow{ID: id, Title: "Check trail access", CreatedAt: now, UpdatedAt: now})
		st.agents = append(st.agents, db.TodoAgentRow{TodoID: id, MachineID: "box", SessionID: id, Title: "Trail access", LinkedAt: now})
		rows = append(rows, proto.Session{MachineID: "box", SessionID: id, Title: "Trail access", Status: proto.StatusWorking, State: proto.StateWorking})
	}
	d := &inventory{Devices: devices.New(devices.Options{}), rows: map[string][]proto.Session{"box": rows}}
	svc := assistant.New(assistant.Options{Hub: &hub{}, Devices: d, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}})
	readRefreshTree(t, svc)
	svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: rows})
	readRefreshTree(t, svc)
	return svc, d, st, rows
}

func readRefreshTree(t testing.TB, svc *assistant.Service) string {
	t.Helper()
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, conversationTreePath, nil))
	if w.Code != http.StatusOK {
		t.Errorf("tree: %d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func TestDirectionTreeCoalescesSessionRefresh(t *testing.T) {
	svc, d, st, rows := newRefreshFixture(t)
	want := readRefreshTree(t, svc)
	if !strings.Contains(want, `"title":"Trail access"`) {
		t.Fatalf("missing active task session: %s", want)
	}
	paused, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	st.pause = sync.OnceFunc(func() { close(paused); <-resume })
	go func() {
		defer close(done)
		update := append([]proto.Session{}, rows...)
		update = append(update, proto.Session{SessionID: "failed-start", Launcher: "unrelated", StartError: "Start failed"})
		svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: update})
	}()
	select {
	case <-paused:
	case <-done:
		t.Fatal("session update did not reach the pause")
	}
	before := st.builds.Load()
	during := readRefreshTree(t, svc)
	close(resume)
	<-done
	after := readRefreshTree(t, svc)
	if after != want || during != want {
		t.Fatal("an unrelated start changed the tree")
	}
	if got := st.builds.Load() - before; got != 1 {
		t.Errorf("tree builds during and after one update = %d, want 1", got)
	}

	// A real session change must make it through both the publication and callback paths.
	updated := append([]proto.Session{}, rows...)
	updated[0].Status, updated[0].State = proto.StatusIdle, proto.StateIdle
	d.mu.Lock()
	d.rows["box"] = updated
	d.mu.Unlock()
	if !svc.FleetEvent(t.Context(), assistantwire.EventFleetSessionsResync, []byte(`{"machine_id":"box"}`)) {
		t.Fatal("session publication was not handled")
	}
	fresh := readRefreshTree(t, svc)
	if fresh == want || !strings.Contains(fresh, `"state":"idle"`) {
		t.Fatalf("session state did not refresh on publication: %s", fresh)
	}
	svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: updated})
	if got := readRefreshTree(t, svc); got != fresh {
		t.Errorf("session callback changed the published tree: %s", got)
	}
}

func BenchmarkDirectionTreeDuringSessionRefresh(b *testing.B) {
	svc, _, st, rows := newRefreshFixture(b)
	var reads, calls int64
	before, after := make(chan struct{}), make(chan struct{})
	var client sync.WaitGroup
	client.Go(func() {
		for range before {
			was := st.builds.Load()
			readRefreshTree(b, svc)
			reads += st.builds.Load() - was
			after <- struct{}{}
		}
	})
	st.pause = func() { calls++; before <- struct{}{}; <-after }
	update := make([]proto.Session, len(rows)+1)
	copy(update, rows)
	for i := 0; b.Loop(); i++ {
		update[len(rows)] = proto.Session{SessionID: fmt.Sprintf("failed-start-%d", i), Launcher: "unrelated", StartError: "Start failed"}
		svc.SessionsChanged(b.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: update})
		was := st.builds.Load()
		readRefreshTree(b, svc)
		reads += st.builds.Load() - was
	}
	close(before)
	client.Wait()
	if calls < int64(b.N) {
		b.Fatalf("fixture paused %d times for %d events", calls, b.N)
	}
	b.ReportMetric(float64(reads)/float64(b.N), "builds/op")
}

type boundedBuildKey struct{}

type afterSessionsInventory struct {
	*inventory
	hookMu sync.Mutex
	after  func(machine string)
}

func (d *afterSessionsInventory) setAfter(fn func(string)) {
	d.hookMu.Lock()
	d.after = fn
	d.hookMu.Unlock()
}

func (d *afterSessionsInventory) Sessions(id string) ([]proto.Session, bool) {
	rows, ok := d.inventory.Sessions(id)
	d.hookMu.Lock()
	fn := d.after
	d.hookMu.Unlock()
	if fn != nil {
		fn(id)
	}
	return rows, ok
}

func (d *afterSessionsInventory) AppendSessions(buf []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(buf, rows...), ok
}

func newBoundedRefreshFixture(t *testing.T) (*assistant.Service, *afterSessionsInventory, *refreshStore, *directionEventHub, []proto.Session) {
	t.Helper()
	st := &refreshStore{directionTreeStore: &directionTreeStore{MemStore: &platformtest.MemStore{}}}
	if err := st.PutSetting(t.Context(), "assistant", assistant.Settings{MachineID: "box", Main: "main"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	st.todos = []db.TodoRow{{ID: "task-0", Title: "Check trail access", CreatedAt: now, UpdatedAt: now}}
	st.agents = []db.TodoAgentRow{{TodoID: "task-0", MachineID: "box", SessionID: "task-0", Title: "Trail access v0", LinkedAt: now}}
	rows := []proto.Session{{MachineID: "box", SessionID: "task-0", Title: "Trail access v0", Status: proto.StatusWorking, State: proto.StateWorking}}
	d := &afterSessionsInventory{inventory: &inventory{Devices: devices.New(devices.Options{}), rows: map[string][]proto.Session{"box": slices.Clone(rows)}}}
	h := &directionEventHub{hub: &hub{}, directionEvents: make(chan struct{}, 4)}
	svc := assistant.New(assistant.Options{Hub: h, Devices: d, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}})
	t.Cleanup(func() {
		st.setOnBuild(nil)
		d.setAfter(nil)
	})
	readRefreshTree(t, svc)
	svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: slices.Clone(rows)})
	h.waitForTree(t, "initial sync")
	return svc, d, st, h, rows
}

func TestDirectionTreeBoundedRebuildUnderContinuousInvalidation(t *testing.T) {
	svc, d, st, h, rows := newBoundedRefreshFixture(t)

	invalReq := make(chan string)
	invalDone := make(chan struct{})
	var mutator sync.WaitGroup
	mutator.Go(func() {
		for title := range invalReq {
			updated := slices.Clone(rows)
			updated[0].Title = title
			d.mu.Lock()
			d.rows["box"] = updated
			d.mu.Unlock()
			svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: updated})
			invalDone <- struct{}{}
		}
	})
	defer func() {
		close(invalReq)
		mutator.Wait()
	}()

	reqCtx, cancelReq := context.WithCancel(context.WithValue(t.Context(), boundedBuildKey{}, true))
	defer cancelReq()

	var reqBuilds, pendingBuild atomic.Int64
	st.setOnBuild(func(ctx context.Context, _ int64) {
		if ctx.Value(boundedBuildKey{}) == nil {
			return
		}
		n := reqBuilds.Add(1)
		if n >= 6 {
			// Guard against livelock: on unfixed code this cancels the request after 6 retries.
			cancelReq()
			return
		}
		pendingBuild.Store(n)
	})
	d.setAfter(func(machine string) {
		if machine != "box" {
			return
		}
		if n := pendingBuild.Swap(0); n > 0 {
			invalReq <- fmt.Sprintf("Trail access v%d", n+1)
			<-invalDone
		}
	})

	// Seed a change so the request enters the build path.
	invalReq <- "Trail access v1"
	<-invalDone

	w := httptest.NewRecorder()
	svc.ServeHTTP(w, httptest.NewRequestWithContext(reqCtx, http.MethodGet, conversationTreePath, nil))
	st.setOnBuild(nil)
	d.setAfter(nil)

	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("bounded GET failed: status=%d len=%d builds=%d body=%q", w.Code, w.Body.Len(), reqBuilds.Load(), w.Body.String())
	}
	if got := reqBuilds.Load(); got != 2 {
		t.Fatalf("builds during continuous invalidation = %d, want 2", got)
	}
	var tree struct {
		Directions []struct {
			Tasks []struct {
				Agents []struct {
					Title string `json:"title"`
				} `json:"agents"`
			} `json:"tasks"`
		} `json:"directions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tree); err != nil {
		t.Fatalf("invalid JSON response: %v body=%q", err, w.Body.String())
	}
	if len(tree.Directions) != 1 || len(tree.Directions[0].Tasks) != 1 || len(tree.Directions[0].Tasks[0].Agents) != 1 ||
		tree.Directions[0].Tasks[0].Agents[0].Title != "Trail access v2" {
		t.Fatalf("bounded GET did not return the latest completed build (v2): %s", w.Body.String())
	}

	// Once invalidations stop, the scheduled background sync must catch up to v3 and broadcast.
	h.waitForTree(t, "background refresh after bounded read")
	beforeCached := st.builds.Load()
	settled := readRefreshTree(t, svc)
	if !strings.Contains(settled, `"title":"Trail access v3"`) {
		t.Fatalf("background refresh did not settle on v3: %s", settled)
	}
	if got := st.builds.Load() - beforeCached; got != 0 {
		t.Fatalf("settled GET triggered %d extra builds, want 0 (cached by background sync)", got)
	}
}

func TestDirectionTreeConcurrentReadersBoundedDuringStorm(t *testing.T) {
	svc, d, st, h, rows := newBoundedRefreshFixture(t)

	invalReq := make(chan string)
	invalDone := make(chan struct{})
	var mutator sync.WaitGroup
	mutator.Go(func() {
		for title := range invalReq {
			updated := slices.Clone(rows)
			updated[0].Title = title
			d.mu.Lock()
			d.rows["box"] = updated
			d.mu.Unlock()
			svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: updated})
			invalDone <- struct{}{}
		}
	})
	defer func() {
		close(invalReq)
		mutator.Wait()
	}()

	const readers = 6
	stormCtx, cancelStorm := context.WithCancel(context.WithValue(t.Context(), boundedBuildKey{}, true))
	defer cancelStorm()

	build1Entered := make(chan struct{})
	releaseBuild1 := make(chan struct{})
	var enterOnce sync.Once
	var reqBuilds atomic.Int64
	st.setOnBuild(func(ctx context.Context, _ int64) {
		if ctx.Value(boundedBuildKey{}) == nil {
			return
		}
		n := reqBuilds.Add(1)
		if n == 1 {
			enterOnce.Do(func() { close(build1Entered) })
			<-releaseBuild1
		}
		if n > 2*readers {
			cancelStorm()
			return
		}
		invalReq <- fmt.Sprintf("Trail access storm-%d", n)
		<-invalDone
	})

	invalReq <- "Trail access storm-0"
	<-invalDone

	type outcome struct {
		code int
		body string
	}
	results := make([]outcome, readers)
	var wg sync.WaitGroup
	wg.Go(func() {
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, httptest.NewRequestWithContext(stormCtx, http.MethodGet, conversationTreePath, nil))
		results[0] = outcome{code: w.Code, body: w.Body.String()}
	})
	<-build1Entered
	var launched sync.WaitGroup
	for i := 1; i < readers; i++ {
		launched.Add(1)
		wg.Go(func() {
			launched.Done()
			w := httptest.NewRecorder()
			svc.ServeHTTP(w, httptest.NewRequestWithContext(stormCtx, http.MethodGet, conversationTreePath, nil))
			results[i] = outcome{code: w.Code, body: w.Body.String()}
		})
	}
	launched.Wait()
	close(releaseBuild1)
	wg.Wait()
	st.setOnBuild(nil)

	for i, res := range results {
		var parsed map[string]any
		if res.code != http.StatusOK || len(res.body) == 0 || json.Unmarshal([]byte(res.body), &parsed) != nil {
			t.Fatalf("reader %d failed: status=%d body=%q", i, res.code, res.body)
		}
	}
	if got := reqBuilds.Load(); got > 2*readers {
		t.Fatalf("concurrent readers performed %d builds, exceeded upper bound %d", got, 2*readers)
	}
	h.waitForTree(t, "post-storm background sync")
}

func TestDirectionTreeCancelledContextReturnsErrorNotEmpty200(t *testing.T) {
	svc, d, st, h, rows := newBoundedRefreshFixture(t)

	checkErrBody := func(name string, w *httptest.ResponseRecorder, wantStatus int, wantCode string) {
		t.Helper()
		if w.Code != wantStatus {
			t.Fatalf("%s: status = %d, want %d; body=%q", name, w.Code, wantStatus, w.Body.String())
		}
		if w.Body.Len() == 0 {
			t.Fatalf("%s: empty body for status %d", name, w.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: non-JSON error body %q: %v", name, w.Body.String(), err)
		}
		if msg, _ := payload["error"].(string); msg == "" {
			t.Fatalf("%s: missing error message in %v", name, payload)
		}
		if wantCode != "" {
			if code, _ := payload["code"].(string); code != wantCode {
				t.Fatalf("%s: code = %q, want %q (%v)", name, code, wantCode, payload)
			}
		}
	}

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	wCanceled := httptest.NewRecorder()
	svc.ServeHTTP(wCanceled, httptest.NewRequestWithContext(canceledCtx, http.MethodGet, conversationTreePath, nil))
	checkErrBody("pre-canceled", wCanceled, http.StatusServiceUnavailable, "")

	expiredCtx, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	wExpired := httptest.NewRecorder()
	svc.ServeHTTP(wExpired, httptest.NewRequestWithContext(expiredCtx, http.MethodGet, conversationTreePath, nil))
	checkErrBody("expired deadline", wExpired, http.StatusGatewayTimeout, "timeout")

	// Cancel deterministically mid-build: must return an error JSON body and leave subsequent reads healthy.
	updated := slices.Clone(rows)
	updated[0].Title = "Trail access mid-cancel"
	d.mu.Lock()
	d.rows["box"] = updated
	d.mu.Unlock()
	svc.SessionsChanged(t.Context(), assistant.DeviceSessions{MachineID: "box", Sessions: updated})

	midCtx, cancelMid := context.WithCancel(context.WithValue(t.Context(), boundedBuildKey{}, true))
	defer cancelMid()
	st.setOnBuild(func(ctx context.Context, _ int64) {
		if ctx.Value(boundedBuildKey{}) != nil {
			cancelMid()
		}
	})
	wMid := httptest.NewRecorder()
	svc.ServeHTTP(wMid, httptest.NewRequestWithContext(midCtx, http.MethodGet, conversationTreePath, nil))
	st.setOnBuild(nil)
	checkErrBody("mid-build cancel", wMid, http.StatusServiceUnavailable, "")

	fresh := readRefreshTree(t, svc)
	if !strings.Contains(fresh, `"title":"Trail access mid-cancel"`) {
		t.Fatalf("subsequent GET after mid-build cancel did not recover: %s", fresh)
	}
	h.waitForTree(t, "post-cancel background sync")
}
