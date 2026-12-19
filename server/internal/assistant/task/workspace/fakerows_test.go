package workspace

import (
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// fakeRow is a listed to-do as the root's listed rows answer Row and DirectionRow, with every answer set by the test.
type fakeRow struct {
	id, partOf    string
	section       assistantwire.TodoBoardSectionKey
	stated        bool
	view          *assistantwire.TodoSummary
	quiet         bool
	direction     string
	directionName string
	project       string
	childSummary  *assistantwire.TodoChildSummary
	createdAt     time.Time
	carriable     bool
	ownDirection  string
	stored        bool
	owner, origin string
	ownerReads    *int
	itemType      string
	parentTitle   string
	subOrder      int
}

func (r *fakeRow) ID() string     { return r.id }
func (r *fakeRow) PartOf() string { return r.partOf }
func (r *fakeRow) Section() (assistantwire.TodoBoardSectionKey, int) {
	return r.section, r.subOrder
}
func (r *fakeRow) Stated() bool                                  { return r.stated }
func (r *fakeRow) View() *assistantwire.TodoSummary              { return r.view }
func (r *fakeRow) Quiet() bool                                   { return r.quiet }
func (r *fakeRow) ItemType() string                              { return r.itemType }
func (r *fakeRow) Direction() string                             { return r.direction }
func (r *fakeRow) DirectionName() string                         { return r.directionName }
func (r *fakeRow) Project() string                               { return r.project }
func (r *fakeRow) ChildSummary() *assistantwire.TodoChildSummary { return r.childSummary }
func (r *fakeRow) ParentTitle() string                           { return r.parentTitle }
func (r *fakeRow) CreatedAt() time.Time                          { return r.createdAt }
func (r *fakeRow) Carriable() bool                               { return r.carriable }
func (r *fakeRow) OwnDirection() string                          { return r.ownDirection }
func (r *fakeRow) DirectionStored() bool                         { return r.stored }
func (r *fakeRow) Origin() string                                { return r.origin }
func (r *fakeRow) Owner() string {
	if r.ownerReads != nil {
		*r.ownerReads++
	}
	return r.owner
}

func rows(in ...*fakeRow) []Row {
	out := make([]Row, len(in))
	for i, r := range in {
		out[i] = r
	}
	return out
}

func ids(in ...string) []wireids.TodoID {
	out := make([]wireids.TodoID, len(in))
	for i, id := range in {
		out[i] = wireids.TodoID(id)
	}
	return out
}

func statusGroup(t *testing.T, board *assistantwire.TodoBoardProjection, key assistantwire.TodoBoardSectionKey) assistantwire.TodoBoardStatusGroup {
	t.Helper()
	for _, g := range board.StatusGroups {
		if g.Key == key {
			return g
		}
	}
	t.Fatalf("board has no %s group", key)
	return assistantwire.TodoBoardStatusGroup{}
}

func TestProjectFoldsStepsUnderTheirGoalAndSurfacesWhatNeedsYou(t *testing.T) {
	goal := &fakeRow{id: "goal", section: assistantwire.TodoBoardSectionKeyInProgress}
	done := &fakeRow{id: "done", partOf: "goal", section: assistantwire.TodoBoardSectionKeyDone}
	ask := &fakeRow{id: "ask", partOf: "goal", section: assistantwire.TodoBoardSectionKeyNeedsYou}
	open := &fakeRow{id: "open", partOf: "goal", section: assistantwire.TodoBoardSectionKeyTodo}
	board := Project(rows(goal, done, ask, open), nil, true, false, nil)

	inProgress := statusGroup(t, board, assistantwire.TodoBoardSectionKeyInProgress)
	if len(inProgress.Entries) != 1 {
		t.Fatalf("in progress entries = %+v, want the goal alone", inProgress.Entries)
	}
	entry := inProgress.Entries[0]
	if entry.TodoID != "goal" || !reflect.DeepEqual(entry.FoldedChildIds, ids("open", "done")) || entry.FoldedCount != 2 ||
		!reflect.DeepEqual(entry.SurfacedChildIds, ids("ask")) {
		t.Fatalf("goal entry = %+v, want open and done folded and ask surfaced", entry)
	}
	// Without the list's rollup the projection sums the goal's direct children itself, on its own summary: the row's
	// stays as it was.
	if want := (assistantwire.TodoChildSummary{Total: 3, Open: 2, NeedsYou: 1, Done: 1}); entry.ChildSummary == nil || *entry.ChildSummary != want {
		t.Fatalf("goal child summary = %+v, want %+v", entry.ChildSummary, want)
	}
	if goal.childSummary != nil {
		t.Fatalf("the goal row's child summary was written: %+v", goal.childSummary)
	}
	if g := statusGroup(t, board, assistantwire.TodoBoardSectionKeyNeedsYou); len(g.Entries) != 1 || g.Entries[0].TodoID != "ask" {
		t.Fatalf("needs you group = %+v, want the surfaced step", g)
	}
	if g := statusGroup(t, board, assistantwire.TodoBoardSectionKeyTodo); g.TotalCount != 1 || g.VisibleCount != 0 {
		t.Fatalf("todo group = %+v, want one folded to-do and no entry", g)
	}
	want := assistantwire.TodoBoardCounts{NeedsYou: 1, InProgress: 1, Todo: 1, Done: 1, OpenTotal: 3}
	if board.Counts != want {
		t.Fatalf("counts = %+v, want %+v", board.Counts, want)
	}
	if len(board.SidebarTree) != 2 || board.SidebarTree[0].TodoID != "ask" || board.SidebarTree[1].TodoID != "goal" {
		t.Fatalf("sidebar = %+v, want the surfaced step, then the goal", board.SidebarTree)
	}
	node := board.SidebarTree[1]
	if node.FoldedCount != 2 || node.NeedsYouCount != 1 || node.ActiveCount != 1 || !reflect.DeepEqual(node.ChildIds, ids("open", "done")) {
		t.Fatalf("goal node = %+v", node)
	}
}

func TestProjectNeverFoldsOpenWorkUnderAClosedGoal(t *testing.T) {
	goal := &fakeRow{id: "goal", section: assistantwire.TodoBoardSectionKeyDone}
	open := &fakeRow{id: "open", partOf: "goal", section: assistantwire.TodoBoardSectionKeyTodo}
	closed := &fakeRow{id: "closed", partOf: "goal", section: assistantwire.TodoBoardSectionKeyCancelled}
	board := Project(rows(goal, open, closed), nil, true, false, nil)

	if g := statusGroup(t, board, assistantwire.TodoBoardSectionKeyTodo); len(g.Entries) != 1 || g.Entries[0].TodoID != "open" {
		t.Fatalf("todo group = %+v, want the open step as its own entry", g)
	}
	done := statusGroup(t, board, assistantwire.TodoBoardSectionKeyDone)
	if len(done.Entries) != 1 || !reflect.DeepEqual(done.Entries[0].FoldedChildIds, ids("closed")) {
		t.Fatalf("done entries = %+v, want the goal with only its closed step folded", done.Entries)
	}
}

func TestProjectKeepsOpenStepsAsTheirOwnEntriesInTheDirectionTree(t *testing.T) {
	goal := &fakeRow{id: "goal", section: assistantwire.TodoBoardSectionKeyInProgress, direction: "d1"}
	open := &fakeRow{id: "open", partOf: "goal", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d1"}
	closed := &fakeRow{id: "closed", partOf: "goal", section: assistantwire.TodoBoardSectionKeyDone, direction: "d1"}
	elsewhere := &fakeRow{id: "elsewhere", partOf: "goal", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d2"}
	board := Project(rows(goal, open, closed, elsewhere), nil, true, true, nil)

	inProgress := statusGroup(t, board, assistantwire.TodoBoardSectionKeyInProgress)
	if len(inProgress.Entries) != 1 || !reflect.DeepEqual(inProgress.Entries[0].FoldedChildIds, ids("closed")) {
		t.Fatalf("in progress entries = %+v, want the goal with its closed step folded", inProgress.Entries)
	}
	todo := statusGroup(t, board, assistantwire.TodoBoardSectionKeyTodo)
	partOf := map[wireids.TodoID]wireids.TodoID{}
	for _, e := range todo.Entries {
		partOf[e.TodoID] = e.PartOf
	}
	if want := map[wireids.TodoID]wireids.TodoID{"open": "goal", "elsewhere": ""}; !reflect.DeepEqual(partOf, want) {
		t.Fatalf("todo entries' parents = %v, want %v (a step in another direction names no parent)", partOf, want)
	}
}

func TestProjectCountsFollowTheListRollupWhenGiven(t *testing.T) {
	waiting := assistantwire.TodoBoardSectionKeyWaiting
	working := &assistantwire.TodoSummary{Section: assistantwire.TodoListSectionWorking}
	needsYou := &assistantwire.TodoSummary{Section: assistantwire.TodoListSectionNeedsYou}
	rollup := &assistantwire.TodoChildSummary{Total: 2, Open: 2}
	in := rows(
		&fakeRow{id: "parent", section: assistantwire.TodoBoardSectionKeyInProgress, childSummary: rollup},
		&fakeRow{id: "carried", partOf: "parent", section: waiting, carriable: true, view: working},
		&fakeRow{id: "decision", partOf: "parent", section: waiting, view: working}, // not carriable: an outside decision
		&fakeRow{id: "stated", section: assistantwire.TodoBoardSectionKeyInProgress, stated: true},
		&fakeRow{id: "own-action", partOf: "stated", section: waiting, carriable: true, view: needsYou},
		&fakeRow{id: "carried-too", partOf: "stated", section: waiting, carriable: true, view: working},
		&fakeRow{id: "closed", section: assistantwire.TodoBoardSectionKeyDone},
		&fakeRow{id: "under-closed", partOf: "closed", section: waiting, carriable: true, view: working},
	)
	list := assistantwire.TodoCounts{NeedsYou: 7, Open: 9}
	board := Project(in, nil, false, false, &list)

	// Carried: a carriable step of an unclosed parent, unless the parent's section was stated and the step's own view
	// needs you.
	want := assistantwire.TodoBoardCounts{NeedsYou: 7, InProgress: 2, Waiting: 3, Done: 1, OpenTotal: 9}
	if board.Counts != want {
		t.Fatalf("counts = %+v, want %+v", board.Counts, want)
	}
	// With the list's rollup the projection adds no child summary: an entry carries its row's.
	for _, e := range statusGroup(t, board, assistantwire.TodoBoardSectionKeyInProgress).Entries {
		if want := map[wireids.TodoID]*assistantwire.TodoChildSummary{"parent": rollup}[e.TodoID]; e.ChildSummary != want {
			t.Fatalf("entry %s has the child summary %+v, want %+v", e.TodoID, e.ChildSummary, want)
		}
	}
	if *rollup != (assistantwire.TodoChildSummary{Total: 2, Open: 2}) {
		t.Fatalf("the parent row's child summary changed: %+v", rollup)
	}
	if !Carried(in[1], in[0], assistantwire.TodoBoardSectionKeyInProgress) || Carried(in[1], in[0], assistantwire.TodoBoardSectionKeyDone) {
		t.Fatal("Carried: an unclosed parent carries a carriable step, a closed one does not")
	}
}

func TestProjectSidebarCountsACarriedStepThatNeedsYouOnlyWhenItsParentDoesNot(t *testing.T) {
	needsYou := assistantwire.TodoBoardSectionKeyNeedsYou
	waiting := assistantwire.TodoBoardSectionKeyWaiting
	viewNeedsYou := &assistantwire.TodoSummary{Section: assistantwire.TodoListSectionNeedsYou}
	in := rows(
		&fakeRow{id: "ask", section: needsYou},
		// Surfaced (its section needs you) and folded (only its view does) steps the parent carries, and one it does
		// not carry: an outside decision.
		&fakeRow{id: "ask-surfaced", partOf: "ask", section: needsYou, carriable: true},
		&fakeRow{id: "ask-folded", partOf: "ask", section: waiting, carriable: true, view: viewNeedsYou},
		&fakeRow{id: "ask-decision", partOf: "ask", section: needsYou},
		&fakeRow{id: "work", section: assistantwire.TodoBoardSectionKeyInProgress},
		&fakeRow{id: "work-surfaced", partOf: "work", section: needsYou, carriable: true},
		&fakeRow{id: "work-folded", partOf: "work", section: waiting, carriable: true, view: viewNeedsYou},
	)
	list := assistantwire.TodoCounts{NeedsYou: 4, Open: 7}
	board := Project(in, nil, true, false, &list)

	nodes := map[wireids.TodoID]assistantwire.TodoBoardSidebarNode{}
	for _, n := range board.SidebarTree {
		nodes[n.TodoID] = n
	}
	// A parent that needs you already counts its carried steps' asks; one that does not counts them.
	for id, want := range map[wireids.TodoID]int{"ask": 2, "work": 2} {
		if n, ok := nodes[id]; !ok || n.NeedsYouCount != want {
			t.Fatalf("sidebar node %s = %+v, want %d that need you", id, n, want)
		}
	}
	if n := nodes["ask"]; !reflect.DeepEqual(n.ChildIds, ids("ask-folded")) || !reflect.DeepEqual(n.SurfacedChildIds, ids("ask-decision", "ask-surfaced")) {
		t.Fatalf("ask node = %+v, want ask-folded folded and both other steps surfaced", n)
	}
	if n := nodes["work"]; !reflect.DeepEqual(n.ChildIds, ids("work-folded")) || !reflect.DeepEqual(n.SurfacedChildIds, ids("work-surfaced")) {
		t.Fatalf("work node = %+v, want work-folded folded and work-surfaced surfaced", n)
	}
}

func TestProjectOrdersDirectionGroups(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	in := rows(
		&fakeRow{id: "s", section: assistantwire.TodoBoardSectionKeyTodo},
		&fakeRow{id: "t", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d4"},
		&fakeRow{id: "u", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d3", createdAt: at},
		&fakeRow{id: "v", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d3", createdAt: at.Add(time.Hour)},
		&fakeRow{id: "w", section: assistantwire.TodoBoardSectionKeyTodo, direction: "d3", createdAt: at.Add(2 * time.Hour)},
		&fakeRow{id: "y", section: assistantwire.TodoBoardSectionKeyInProgress, direction: "d2"},
		&fakeRow{id: "z", section: assistantwire.TodoBoardSectionKeyInProgress, direction: "d2"},
		&fakeRow{id: "x", section: assistantwire.TodoBoardSectionKeyNeedsYou, direction: "d1"},
	)
	board := Project(in, map[string]string{"d1": " One ", "d3": "Three"}, false, false, nil)

	var got []wireids.ConversationID
	for _, g := range board.DirectionGroups {
		got = append(got, g.DirectionID)
	}
	// Needs you first, then work in progress, then the bigger group, and the ungrouped last.
	if want := []wireids.ConversationID{"d1", "d2", "d3", "d4", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("direction groups = %v, want %v", got, want)
	}
	d1, d3 := board.DirectionGroups[0], board.DirectionGroups[2]
	if d1.Label != "One" || d1.Counts.NeedsYou != 1 || d1.Counts.Total != 1 {
		t.Fatalf("d1 = %+v, want its trimmed label and one to-do that needs you", d1)
	}
	if !reflect.DeepEqual(d3.TodoIds, ids("w", "v", "u")) {
		t.Fatalf("d3 to-dos = %v, want the newest first", d3.TodoIds)
	}
}

func TestProjectGroupsByProjectRepositoriesOrDirection(t *testing.T) {
	in := rows(
		&fakeRow{id: "p", project: "proj", direction: "d1", section: assistantwire.TodoBoardSectionKeyTodo},
		&fakeRow{id: "r", direction: "d1", section: assistantwire.TodoBoardSectionKeyInProgress},
		&fakeRow{id: "a", direction: "d2", directionName: "Two", section: assistantwire.TodoBoardSectionKeyNeedsYou},
		&fakeRow{id: "q", direction: "d2", directionName: "Two", section: assistantwire.TodoBoardSectionKeyNeedsYou, quiet: true},
		&fakeRow{id: "f", direction: "d2", directionName: "Two", section: assistantwire.TodoBoardSectionKeyDone},
	)
	repos := map[string][]repository.TaskRepository{"r": {{RepoID: "repo-b"}, {RepoID: "repo-a", DirectoryAlias: "Alias A"}}}
	got := ProjectGroups(in, repos, map[string]string{"proj": "Project title"})

	want := []assistantwire.TodoBoardProjectGroup{
		{Key: "direction:d1/project:proj", DirectionID: "d1", Project: "proj", Label: "Project title", TodoIds: ids("p"),
			Counts: assistantwire.TodoBoardProjectCounts{Total: 1, Open: 1}},
		{Key: "direction:d1/repositories/repo-a/repo-b", DirectionID: "d1", TodoIds: ids("r"),
			Repositories: []assistantwire.TodoBoardRepository{{RepoID: "repo-a", Label: "Alias A"}, {RepoID: "repo-b", Label: "repo-b"}},
			Counts:       assistantwire.TodoBoardProjectCounts{Total: 1, Open: 1}},
		{Key: "direction:d2", DirectionID: "d2", Label: "Two", TodoIds: ids("a", "q", "f"),
			Counts: assistantwire.TodoBoardProjectCounts{Total: 3, Open: 2, NeedsYou: 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("project groups =\n%+v\nwant\n%+v", got, want)
	}
}

func TestEffectiveDirectionsResolveOwnOwnerOriginAncestorAndUmbrella(t *testing.T) {
	reads := map[string]*int{}
	row := func(r fakeRow) DirectionRow {
		n := 0
		reads[r.id] = &n
		r.ownerReads = &n
		return &r
	}
	in := []DirectionRow{
		row(fakeRow{id: "own", ownDirection: " d1 ", owner: "lead"}),
		row(fakeRow{id: "owner", owner: "lead"}),
		row(fakeRow{id: "origin", owner: "nobody", origin: "conv"}),
		row(fakeRow{id: "step", partOf: "own"}),
		row(fakeRow{id: "stored", stored: true, owner: "lead"}),
		row(fakeRow{id: "umbrella"}),
		row(fakeRow{id: "u1", partOf: "umbrella", ownDirection: "d2"}),
		row(fakeRow{id: "u2", partOf: "umbrella", ownDirection: "d2"}),
		row(fakeRow{id: "u3", partOf: "umbrella"}),
		row(fakeRow{id: "split"}),
		row(fakeRow{id: "s1", partOf: "split", ownDirection: "d1"}),
		row(fakeRow{id: "s2", partOf: "split", ownDirection: "d2"}),
	}
	directions := map[string]string{"d1": "One", "d2": "Two", "lead": "Lead", "conv": "Conversation"}
	got := EffectiveDirections(in, directions)

	// A stored direction is the to-do's even when it is none; a to-do that resolves to none (split, its children
	// disagreeing) has no entry.
	want := map[string]string{
		"own": "d1", "owner": "lead", "origin": "conv", "step": "d1", "stored": "",
		"umbrella": "d2", "u1": "d2", "u2": "d2", "u3": "d2", "s1": "d1", "s2": "d2",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effective directions = %v, want %v", got, want)
	}
	// The owner is read only for a to-do with no direction of its own.
	if *reads["own"] != 0 || *reads["stored"] != 0 || *reads["owner"] == 0 {
		t.Fatalf("owner reads = own %d, stored %d, owner %d", *reads["own"], *reads["stored"], *reads["owner"])
	}
}

func TestEffectiveDirectionsTakeStoredDirectionsAsTheyAre(t *testing.T) {
	reads := 0
	in := []DirectionRow{
		&fakeRow{id: "a", ownDirection: "d1", owner: "lead", ownerReads: &reads},
		&fakeRow{id: "b", stored: true, owner: "lead", ownerReads: &reads},
	}
	got := EffectiveDirections(in, map[string]string{"d1": "One", "lead": "Lead"})
	if want := map[string]string{"a": "d1", "b": ""}; !reflect.DeepEqual(got, want) || reads != 0 {
		t.Fatalf("effective directions = %v (owner read %d times), want %v and no owner read", got, reads, want)
	}
}

func TestViewPredicates(t *testing.T) {
	done := assistantwire.TodoSummary{Phase: assistantwire.TodoPhaseDone}
	someday := assistantwire.TodoSummary{Section: assistantwire.TodoListSectionSomeday}
	needs := assistantwire.TodoSummary{Section: assistantwire.TodoListSectionNeedsYou}
	if !ViewIsClosed(done) || !ViewIsClosed(assistantwire.TodoSummary{Section: assistantwire.TodoListSectionDone}) || ViewIsClosed(needs) {
		t.Fatal("ViewIsClosed: done by phase or section, and nothing else")
	}
	if ViewCountsAsOpen(done) || ViewCountsAsOpen(someday) || !ViewCountsAsOpen(needs) {
		t.Fatal("ViewCountsAsOpen: neither done nor someday")
	}
	if !ViewNeedsYou(needs, false) || ViewNeedsYou(needs, true) || ViewNeedsYou(someday, false) {
		t.Fatal("ViewNeedsYou: the needs-you section, unless quiet")
	}
	if !OpenSection(assistantwire.TodoBoardSectionKeyCanWait) || OpenSection(assistantwire.TodoBoardSectionKeySomeday) ||
		!ClosedSection(assistantwire.TodoBoardSectionKeyCancelled) || ClosedSection(assistantwire.TodoBoardSectionKeyWaiting) {
		t.Fatal("OpenSection / ClosedSection")
	}
}
