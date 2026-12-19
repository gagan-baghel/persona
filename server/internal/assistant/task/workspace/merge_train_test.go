package workspace

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/todo/mergetrain"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const mergeTrainPattern = "GET /api/v1/todos/mergetrain"

var trainStart = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// openPR is an open PR of to-do todo in repo, queued minutes after trainStart.
func openPR(todo string, number, minutes int) mergetrain.Entry {
	return mergetrain.Entry{TodoID: todo, RepoKey: "github.com/example/repo", PRNumber: number, PRURL: "https://github.com/example/repo/pull/" + strconv.Itoa(number),
		QueuedAt: trainStart.Add(time.Duration(minutes) * time.Minute), CheckedAt: trainStart}
}

func trainTask(id string, entries ...mergetrain.Entry) (fakeTask, *map[string]bool) {
	var excluded map[string]bool
	return fakeTask{id: id, entries: entries, excluded: &excluded}, &excluded
}

func TestProjectMergeTrainHandsEachToDoItsOwnExclusions(t *testing.T) {
	h := newHost(platformtest.NewBase(t))
	first, second := openPR("t1", 1, 0), openPR("t2", 2, 5)
	ownPR := openPR("t2", 3, 1)
	t1, ex1 := trainTask("t1", first)
	t2, ex2 := trainTask("t2", second, ownPR)
	h.trains = []MergeTrainTask{t1, t2}
	h.exclusions = map[string]map[string]bool{"t2": {ownPR.PRURL: true}}

	snap, err := New(h).ProjectMergeTrain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := h.askedOf(); !slices.Equal(got, []string{"inventory", "trains", "exclusions"}) {
		t.Fatalf("asked %v", got)
	}
	if len(h.exclusionIDs) != 1 || !slices.Equal(h.exclusionIDs[0], []string{"t1", "t2"}) {
		t.Fatalf("exclusions asked for %v", h.exclusionIDs)
	}
	if *ex1 != nil || len(*ex2) != 1 {
		t.Fatalf("t1 was handed %v, t2 %v", *ex1, *ex2)
	}
	head, ok := snap.Head("github.com/example/repo")
	if !ok || head.PRURL != first.PRURL || len(snap.Repos) != 1 || len(snap.Repos[0].Queue) != 1 || snap.Repos[0].Queue[0].PRURL != second.PRURL {
		t.Fatalf("snapshot %+v", snap)
	}
}

func TestProjectMergeTrainStopsWhereItCannotRead(t *testing.T) {
	h := newHost(platformtest.NewBase(t))
	h.inventoryErr = errBookDown
	if _, err := New(h).ProjectMergeTrain(t.Context()); err == nil {
		t.Fatal("projected without the inventory")
	}
	if got := h.askedOf(); !slices.Equal(got, []string{"inventory"}) {
		t.Fatalf("asked %v after the inventory failed", got)
	}

	h = newHost(platformtest.NewBase(t))
	task, _ := trainTask("t1", openPR("t1", 1, 0))
	h.trains = []MergeTrainTask{task}
	h.exclusionsErr = errBookDown
	if _, err := New(h).ProjectMergeTrain(t.Context()); err == nil {
		t.Fatal("projected without the exclusions")
	}
}

func getMergeTrain(t *testing.T, base *platformtest.FakeBase, role string) *httptest.ResponseRecorder {
	t.Helper()
	fn := base.Route(mergeTrainPattern)
	if fn == nil {
		t.Fatalf("no route %q among %v", mergeTrainPattern, base.Patterns())
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/todos/mergetrain", nil)
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	fn(w, r)
	return w
}

func TestMergeTrainRouteHidesOnlyFromAnExtension(t *testing.T) {
	base := platformtest.NewBase(t)
	h := newHost(base)
	head, next := openPR("t1", 1, 0), openPR("t2", 2, 5)
	t1, _ := trainTask("t1", head)
	t2, _ := trainTask("t2", next)
	h.trains = []MergeTrainTask{t1, t2}
	h.hidden = map[string]bool{"t1": true}
	New(h).MergeTrainRoutes()

	var full, ext assistantwire.MergeTrainSnapshot
	if w := getMergeTrain(t, base, ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &full) != nil {
		t.Fatalf("a full device: %d %s", w.Code, w.Body)
	}
	if len(h.hiddenAsked) != 0 || full.Repos[0].Head == nil || full.Repos[0].Head.TodoID != "t1" {
		t.Fatalf("a full device's view %+v (asked %v)", full, h.hiddenAsked)
	}
	if w := getMergeTrain(t, base, "extension"); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ext) != nil {
		t.Fatalf("an extension: %d %s", w.Code, w.Body)
	}
	if len(h.hiddenAsked) != 1 || !slices.Equal(h.hiddenAsked[0], []string{"t1", "t2"}) {
		t.Fatalf("asked what the extension may see of %v", h.hiddenAsked)
	}
	if ext.Repos[0].Head != nil || len(ext.Repos[0].Queue) != 1 || ext.Repos[0].Queue[0].Position != 2 || ext.Repos[0].Queue[0].TodoID != "t2" {
		t.Fatalf("an extension's view %+v", ext)
	}
	if _, seen := ext.ByTodo["t1"]; seen {
		t.Fatalf("an extension sees the hidden to-do's badge: %+v", ext.ByTodo)
	}

	h.loadErr = errBookDown
	if w := getMergeTrain(t, base, "extension"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), errBookDown.Error()) {
		t.Fatalf("an extension while the book cannot load: %d %s", w.Code, w.Body)
	}
	h.inventoryErr = errBookDown
	if w := getMergeTrain(t, base, ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("without the inventory: %d %s", w.Code, w.Body)
	}
}

func TestMergeTrainSnapshotResponsePlacesEachPRBehindTheOneItCanSee(t *testing.T) {
	head, second, third, fourth := openPR("t1", 1, 0), openPR("t2", 2, 5), openPR("t1", 3, 9), openPR("t3", 4, 12)
	head.Approved = true
	snap := mergetrain.Snapshot{Repos: []mergetrain.RepoSnapshot{{RepoKey: "github.com/example/repo", Head: &head, Queue: []mergetrain.Entry{second, third, fourth}}}}

	resp := MergeTrainSnapshotResponse(snap, nil)
	repo := resp.Repos[0]
	if repo.Head == nil || repo.Head.Position != 1 || repo.Head.Policy != assistantwire.MergeTrainApproved {
		t.Fatalf("head %+v", repo.Head)
	}
	if repo.Queue[0].Position != 2 || repo.Queue[2].Position != 4 || repo.Queue[0].Policy != assistantwire.MergeTrainHumanReviewRequired {
		t.Fatalf("queue %+v", repo.Queue)
	}
	if b := resp.ByTodo["t1"]; b.Position != 1 || b.AheadPRURL != "" {
		t.Fatalf("t1's badge %+v: its head PR is the nearer one", b)
	}
	if b := resp.ByTodo["t2"]; b.Position != 2 || b.AheadPRURL != head.PRURL {
		t.Fatalf("t2's badge %+v", b)
	}

	if b := resp.ByTodo["t3"]; b.Position != 4 || b.AheadPRURL != third.PRURL {
		t.Fatalf("t3's badge %+v", b)
	}

	hidden := MergeTrainSnapshotResponse(snap, map[string]bool{"t1": true, "t2": true})
	if h := hidden.Repos[0].Head; h != nil {
		t.Fatalf("hidden head %+v", h)
	}
	if q := hidden.Repos[0].Queue; len(q) != 1 || q[0].Position != 4 {
		t.Fatalf("queue without t1 and t2 %+v: positions stay those of the whole train", q)
	}
	if b := hidden.ByTodo["t3"]; b.Position != 4 || b.AheadPRURL != "" {
		t.Fatalf("t3's badge without t1 and t2 %+v: the PR ahead of it is hidden", b)
	}
	if _, ok := hidden.ByTodo["t1"]; ok {
		t.Fatalf("a hidden to-do's badge: %+v", hidden.ByTodo)
	}
	snap.Repos[0].Queue = []mergetrain.Entry{second, fourth}
	if b := MergeTrainSnapshotResponse(snap, map[string]bool{"t1": true}).ByTodo["t2"]; b.Position != 2 || b.AheadPRURL != "" {
		t.Fatalf("the first queued PR behind a hidden head: %+v", b)
	}

	snap.Repos[0].Head = nil
	snap.Repos[0].Queue = []mergetrain.Entry{second}
	if resp := MergeTrainSnapshotResponse(snap, map[string]bool{"t2": true}); len(resp.Repos) != 0 {
		t.Fatalf("a repository with nothing left to show: %+v", resp.Repos)
	}
}
