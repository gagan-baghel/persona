package kb

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func lessonRecord(id, kind, text string) ProjectMemoryRecord {
	return ProjectMemoryRecord{ID: id, Type: ProjectMemoryLesson, Kind: kind, Conclusion: text, TodoID: "todo-1",
		Verification: ProjectMemoryAccepted, Seen: 1, RecordedAt: "2026-11-21T01:00:00Z",
		FirstSeenAt: "2026-11-21T01:00:00Z", LastSeenAt: "2026-11-21T01:00:00Z", Sources: []string{"todo-1"}}
}

func appendLessons(t *testing.T, e *Engine, slug string, records ...ProjectMemoryRecord) {
	t.Helper()
	if _, err := e.UpdateProjectLessons(slug, func(ProjectLessons) ([]ProjectMemoryRecord, error) { return records, nil }); err != nil {
		t.Fatal(err)
	}
}

func liveIDs(l ProjectLessons) []string {
	var out []string
	for _, r := range l.Live {
		out = append(out, r.ID)
	}
	return out
}

// Only the newest version of each lesson is live: a lesson taught again supersedes the one before, and a tombstone
// ends a chain and keeps the deleted lesson's kind and text.
func TestProjectLessonsKeepTheNewestVersion(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	appendLessons(t, e, "persona",
		lessonRecord("lesson-a", LessonMissingContext, "The staging hub needs its own token."),
		lessonRecord("lesson-b", LessonWastedStep, "Rebuilding the whole app took longer than the test."))
	again := lessonRecord("lesson-a2", LessonMissingContext, "The staging hub needs its own token.")
	again.SupersedesID, again.Seen = "lesson-a", 2
	appendLessons(t, e, "persona", again)
	appendLessons(t, e, "persona", ProjectMemoryRecord{ID: "lesson-b-retired", Type: ProjectMemoryLessonRetired,
		SupersedesID: "lesson-b", Kind: LessonWastedStep, Conclusion: "Rebuilding the whole app took longer than the test."})

	got := e.ProjectLessons("persona")
	if ids := liveIDs(got); len(ids) != 1 || ids[0] != "lesson-a2" {
		t.Fatalf("live = %v, want only the newest version of lesson a", ids)
	}
	if r, ok := got.Find("lesson-a2"); !ok || r.Seen != 2 {
		t.Fatalf("find = %+v %v", r, ok)
	}
	if _, ok := got.Find("lesson-a"); ok {
		t.Fatal("an older version was found as live")
	}
	if len(got.Retired) != 1 || got.Retired[0].Conclusion == "" || got.Retired[0].Kind != LessonWastedStep {
		t.Fatalf("retired = %+v", got.Retired)
	}
	if want := map[string]string{"lesson-b": got.Retired[0].Conclusion, "lesson-b-retired": got.Retired[0].Conclusion}; !maps.Equal(got.RetiredTextByID, want) {
		t.Fatalf("retired texts = %v, want %v", got.RetiredTextByID, want)
	}
	for _, id := range []string{"lesson-a", "lesson-a2", "lesson-b", "lesson-b-retired"} {
		if !got.IDs[id] {
			t.Fatalf("ids = %v, missing %s", got.IDs, id)
		}
	}
	if none := e.ProjectLessons("other"); len(none.Live) != 0 || len(none.IDs) != 0 {
		t.Fatalf("a project without memory.jsonl has lessons: %+v", none)
	}
}

// A write is checked against the lessons as they are under the lock: an ID that is taken, a supersede of a version that
// is no longer the newest, two successors of one version and a tombstone naming no lesson are refused, and a refused
// plan writes nothing.
func TestUpdateProjectLessonsRefusesStaleWrites(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	appendLessons(t, e, "persona", lessonRecord("lesson-a", LessonImprovement, "Run the focused test first."))
	edited := lessonRecord("lesson-a2", LessonImprovement, "Run the focused test before the whole suite.")
	edited.SupersedesID = "lesson-a"
	appendLessons(t, e, "persona", edited)
	path := e.Store.Path(KindProject, "persona", "memory.jsonl")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := lessonRecord("lesson-a3", LessonImprovement, "An edit from an old page.")
	stale.SupersedesID = "lesson-a"
	first, second := lessonRecord("lesson-x", LessonImprovement, "One."), lessonRecord("lesson-y", LessonImprovement, "Two.")
	first.SupersedesID, second.SupersedesID = "lesson-a2", "lesson-a2"
	for name, c := range map[string]struct {
		records []ProjectMemoryRecord
		stale   bool
	}{
		"taken id":         {records: []ProjectMemoryRecord{lessonRecord("lesson-a", LessonImprovement, "Again.")}},
		"stale supersede":  {records: []ProjectMemoryRecord{stale}, stale: true},
		"two successors":   {records: []ProjectMemoryRecord{first, second}, stale: true},
		"tombstone target": {records: []ProjectMemoryRecord{{ID: "lesson-t", Type: ProjectMemoryLessonRetired}}},
		"no text":          {records: []ProjectMemoryRecord{lessonRecord("lesson-e", LessonImprovement, " ")}},
		"not a lesson":     {records: []ProjectMemoryRecord{{ID: "lesson-o", Type: ProjectMemoryOutcome, Conclusion: "x"}}},
	} {
		_, err := e.UpdateProjectLessons("persona", func(ProjectLessons) ([]ProjectMemoryRecord, error) { return c.records, nil })
		if err == nil || c.stale != errors.Is(err, ErrLessonChanged) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("a refused write changed memory.jsonl:\n%s", after)
	}
	// The plan sees the lessons as they are now, and an error from it writes nothing either.
	_, err = e.UpdateProjectLessons("persona", func(cur ProjectLessons) ([]ProjectMemoryRecord, error) {
		if ids := liveIDs(cur); len(ids) != 1 || ids[0] != "lesson-a2" {
			t.Fatalf("plan saw %v", ids)
		}
		return nil, errors.New("nothing to learn")
	})
	if err == nil {
		t.Fatal("the plan's error was dropped")
	}
}

// Lessons sit in memory.jsonl beside M1's records without changing what dispatch reads of them: a file with only
// lessons still has no usable dispatch memory (the legacy prompt stays), and in a mixed file the outcomes, decisions
// and pitfalls come back as before.
func TestProjectLessonsLeaveDispatchMemoryAlone(t *testing.T) {
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "lessons-only")
	appendLessons(t, e, "lessons-only", lessonRecord("lesson-a", LessonMissingContext, "Ask which account to use."))
	if _, ok := e.ProjectMemoryForDispatch("lessons-only", 5, 5, 3); ok {
		t.Fatal("a lessons-only file was taken as dispatch memory")
	}
	putMemoryProject(t, e, "mixed")
	outcome := ProjectMemoryRecord{ID: "todo-1/box/s1/1/0", TodoID: "todo-1", Type: ProjectMemoryOutcome,
		Conclusion: "Shipped.", Verification: ProjectMemoryAgentReported}
	pitfall := ProjectMemoryRecord{ID: "todo-1/box/s1/1/0/pitfall/1", TodoID: "todo-1", Type: ProjectMemoryPitfall,
		Conclusion: "The cache hid the change.", Verification: ProjectMemoryAgentReported}
	if err := e.AppendProjectMemoryBatch("mixed", []ProjectMemoryRecord{pitfall, outcome}); err != nil {
		t.Fatal(err)
	}
	appendLessons(t, e, "mixed", lessonRecord("lesson-a", LessonWastedStep, "Clear the cache before measuring."))
	got, ok := e.ProjectMemoryForDispatch("mixed", 5, 5, 3)
	if !ok || len(got.Outcomes) != 1 || len(got.Pitfalls) != 1 || len(got.Decisions) != 0 ||
		got.Outcomes[0].ID != outcome.ID || got.Pitfalls[0].ID != pitfall.ID {
		t.Fatalf("dispatch memory = %+v %v", got, ok)
	}
	if l := e.ProjectLessons("mixed"); len(l.Live) != 1 || len(l.IDs) != 1 {
		t.Fatalf("lessons read M1 records: %+v", l)
	}
}

// A lessons read goes through a bounded tail of memory.jsonl; a lesson cut off at the start is skipped, not misread.
func TestProjectLessonsReadABoundedTail(t *testing.T) {
	old := projectLessonsScanMost
	t.Cleanup(func() { projectLessonsScanMost = old })
	projectLessonsScanMost = 1 << 10
	e := projectMemoryEngine(t, t.TempDir())
	putMemoryProject(t, e, "persona")
	appendLessons(t, e, "persona", lessonRecord("lesson-old", LessonImprovement, "An old lesson."))
	filler := ProjectMemoryRecord{ID: "todo-2/box/s1/1/0", Type: ProjectMemoryOutcome, Conclusion: strings.Repeat("x", 2000)}
	if err := e.AppendProjectMemoryBatch("persona", []ProjectMemoryRecord{filler}); err != nil {
		t.Fatal(err)
	}
	appendLessons(t, e, "persona", lessonRecord("lesson-new", LessonImprovement, "A new lesson."))
	if ids := liveIDs(e.ProjectLessons("persona")); len(ids) != 1 || ids[0] != "lesson-new" {
		t.Fatalf("live = %v, want only the lesson within the bound", ids)
	}
}

func TestProjectLessonsRetiredChainAtTailBoundary(t *testing.T) {
	oldLimit := projectLessonsScanMost
	t.Cleanup(func() { projectLessonsScanMost = oldLimit })
	e := projectMemoryEngine(t, t.TempDir())
	const slug = "persona"
	putMemoryProject(t, e, slug)
	original := lessonRecord("lesson-original", LessonImprovement, "Run the focused test first.")
	appendLessons(t, e, slug, original)
	size := func() int64 {
		t.Helper()
		info, err := os.Stat(e.Store.Path(KindProject, slug, "memory.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	startOfEdit := size()
	edit := lessonRecord("lesson-edited", LessonImprovement, "Run the focused test before the suite.")
	edit.SupersedesID = original.ID
	tombstone := ProjectMemoryRecord{ID: "lesson-deleted", Type: ProjectMemoryLessonRetired,
		SupersedesID: edit.ID, Kind: edit.Kind, Conclusion: edit.Conclusion}
	appendLessons(t, e, slug, edit, tombstone)
	tailSize := size() - startOfEdit

	for _, tc := range []struct {
		name string
		size int64
		want map[string]string
	}{
		{"full chain", size(), map[string]string{original.ID: original.Conclusion, edit.ID: edit.Conclusion, tombstone.ID: edit.Conclusion}},
		{"edit starts at cutoff", tailSize, map[string]string{original.ID: "", edit.ID: edit.Conclusion, tombstone.ID: edit.Conclusion}},
		{"edit clipped", tailSize - 1, map[string]string{edit.ID: "", tombstone.ID: edit.Conclusion}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectLessonsScanMost = tc.size
			got := e.ProjectLessons(slug)
			if !maps.Equal(got.RetiredTextByID, tc.want) || len(got.Live) != 0 {
				t.Fatalf("retired texts = %v, want %v; live = %v, want none", got.RetiredTextByID, tc.want, liveIDs(got))
			}
		})
	}
}

func TestLessonKey(t *testing.T) {
	if a, b := LessonKey("Run the focused test first."), LessonKey("  run THE focused-test first "); a != b || a == "" {
		t.Fatalf("keys %q and %q differ", a, b)
	}
	if LessonKey("先跑单个测试。") != LessonKey("先跑 单个测试") {
		t.Fatal("CJK punctuation and spaces changed the key")
	}
	if !ValidLessonKind(LessonMissingContext) || ValidLessonKind("rule") {
		t.Fatal("kind check")
	}
}

func TestLessonsToShowOrderAndBounds(t *testing.T) {
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	lesson := func(id, kind string, seen int, ago time.Duration, text string) ProjectMemoryRecord {
		at := now.Add(-ago).Format(time.RFC3339Nano)
		return ProjectMemoryRecord{ID: id, Type: ProjectMemoryLesson, Kind: kind, Conclusion: text, Seen: seen, LastSeenAt: at, RecordedAt: at}
	}
	day := 24 * time.Hour
	live := []ProjectMemoryRecord{
		lesson("new-once", LessonImprovement, 1, day, "a"),
		lesson("old-thrice", LessonImprovement, 3, 30*day, "b"),
		lesson("stale-many", LessonMissingContext, 9, 91*day, "c"),
		lesson("third-improvement", LessonImprovement, 2, 2*day, "d"),
		lesson("mistake", LessonRepeatedMistake, 1, 3*day, "e"),
		lesson("waste", LessonWastedStep, 1, 4*day, "f"),
		lesson("context", LessonMissingContext, 1, 5*day, "g"),
		lesson("mistake-2", LessonRepeatedMistake, 1, 6*day, "h"),
	}
	var ids []string
	for _, r := range LessonsToShow(live, now) {
		ids = append(ids, r.ID)
	}
	want := []string{"old-thrice", "third-improvement", "mistake", "waste", "context"}
	if !slices.Equal(ids, want) {
		t.Fatalf("shown = %v, want %v", ids, want)
	}
	long := strings.Repeat("长", 700)
	if got := LessonsToShow([]ProjectMemoryRecord{lesson("long-1", LessonImprovement, 2, day, long),
		lesson("long-2", LessonWastedStep, 1, day, long), lesson("short", LessonMissingContext, 1, day, "short")}, now); len(got) != 2 ||
		got[0].ID != "long-1" || got[1].ID != "short" {
		t.Fatalf("runes bound = %+v", got)
	}
}

func TestPlanLessonsMergesAndHonoursDeletions(t *testing.T) {
	now := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	old := ProjectMemoryRecord{ID: "lesson-a", Type: ProjectMemoryLesson, Kind: LessonMissingContext,
		Conclusion: "The staging hub needs its own token (owner's words).", Verification: ProjectMemoryOwner, Seen: 2,
		RecordedAt: "2026-11-01T00:00:00Z", FirstSeenAt: "2026-10-01T00:00:00Z", LastSeenAt: "2026-11-01T00:00:00Z",
		Sources: []string{"todo-1", "todo-2"}}
	same := ProjectMemoryRecord{ID: "lesson-b", Type: ProjectMemoryLesson, Kind: LessonWastedStep,
		Conclusion: "Run the focused test before the whole suite.", Seen: 1, RecordedAt: "2026-11-02T00:00:00Z", Sources: []string{"todo-3"}}
	cur := ProjectLessons{Live: []ProjectMemoryRecord{same, old},
		RetiredTextByID: map[string]string{"lesson-x": "Always rebuild everything.", "lesson-c": "Always rebuild everything."},
		IDs:             map[string]bool{"lesson-a": true, "lesson-b": true, "lesson-c": true, "lesson-x": true}}
	key := LessonKeyForCompletion("todo-9", now)
	got := PlanLessons(cur, "todo-9", key, now, []FoundLesson{
		NewFoundLesson(LessonMissingContext, "Staging needs a separate token.", "lesson-a"),
		NewFoundLesson(LessonImprovement, "run the focused test, before the whole suite", ""),
		NewFoundLesson(LessonImprovement, "ALWAYS rebuild everything", ""),
		NewFoundLesson(LessonRepeatedMistake, "Check the landscape layout before handing in.", "lesson-gone"),
	})
	if len(got) != 3 {
		t.Fatalf("plan = %+v, want two merges and one new lesson", got)
	}
	a, b, n := got[0], got[1], got[2]
	if a.SupersedesID != "lesson-a" || a.Seen != 3 || a.Conclusion != old.Conclusion || a.Verification != ProjectMemoryOwner ||
		a.FirstSeenAt != old.FirstSeenAt || !slices.Equal(a.Sources, []string{"todo-1", "todo-2", "todo-9"}) || a.TodoID != "todo-9" ||
		!strings.HasPrefix(a.ID, key+"-") || a.LastSeenAt != now.Format(time.RFC3339Nano) {
		t.Fatalf("merge by same_as = %+v", a)
	}
	if b.SupersedesID != "lesson-b" || b.Seen != 2 || b.Kind != LessonWastedStep || b.FirstSeenAt != same.RecordedAt {
		t.Fatalf("merge by text = %+v", b)
	}
	if n.SupersedesID != "" || n.Seen != 1 || n.Kind != LessonRepeatedMistake || n.Verification != ProjectMemoryAccepted ||
		!slices.Equal(n.Sources, []string{"todo-9"}) {
		t.Fatalf("new lesson = %+v", n)
	}
	for _, r := range got {
		cur.IDs[r.ID] = true
	}
	if again := PlanLessons(cur, "todo-9", key, now, []FoundLesson{NewFoundLesson(LessonWastedStep, "Something new.", "")}); again != nil {
		t.Fatalf("a completion learned from twice: %+v", again)
	}
	cur2 := ProjectLessons{Live: []ProjectMemoryRecord{old}, IDs: map[string]bool{"lesson-a": true}}
	if again := PlanLessons(cur2, "todo-2", LessonKeyForCompletion("todo-2", now.Add(time.Hour)), now, []FoundLesson{NewFoundLesson(LessonMissingContext, "x", "lesson-a")}); again != nil {
		t.Fatalf("the same to-do taught a lesson twice: %+v", again)
	}
}
