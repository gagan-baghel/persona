//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

const lessonsAnswer = `{"lessons":[
	{"kind":"missing_context","text":"登录页要在 iPad 原版模拟器上复现，瘦身的复现不了。","same_as":""},
	{"kind":"repeated_mistake","text":"改完布局先跑横屏截图测试再交。","same_as":""},
	{"kind":"rule","text":"不是四种之一的不记。","same_as":""}]}`

// lessonsEnv is outcomeEnv with lessons on (unless off) and the task supervised from conv1 with one criterion.
func lessonsEnv(t *testing.T, on bool) (*Service, *fakeHub, Todo) {
	t.Helper()
	s, f, todo := outcomeEnv(t, nil, outcomeReply)
	// The agent's session names its computer and finished its turn, so a rework reaches it.
	f.setSessions("box", proto.Session{MachineID: "box", SessionID: "s1", Title: "修登录", Cwd: "/code/weather/ios",
		Status: proto.StatusDone, LastText: outcomeReply})
	f.outcome = `{"outcome":"修好了","links":[],"decisions":[],"pitfalls":[]}`
	f.lessons = lessonsAnswer
	setSettings(t, s, func(v *Settings) {
		v.Main = "conv1" // #5732: acceptance comes from the supervising main conversation, not Origin alone.
		if on {
			v.TaskLessons = new(true)
		}
	})
	s.superviseTodo(context.Background(), todo.ID, "conv1", []string{"横屏不再崩溃"}, 0)
	return s, f, todoNow(s, todo.ID)
}

func lessonsAsked(f *fakeHub) []modelCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.lessonsAsked)
}

// acceptAfterRework records that the task was sent back once with a criterion not met (as task_review's rework writes
// its ledger; this store keeps no feed for the rework's message to the agent), then accepts it with task_review.
func acceptAfterRework(t *testing.T, s *Service, todo Todo) {
	t.Helper()
	if _, _, err := s.updateSupervision(context.Background(), todo.ID, func(v *Supervision) bool {
		v.Round++
		v.State = reviewRework
		v.Reviews = append(v.Reviews, TaskReview{At: time.Now().UTC(), Verdict: reviewRework, Round: v.Round,
			Note:   "横屏还会崩，先在原版模拟器上复现",
			Checks: []ReviewCheck{{Criterion: "横屏不再崩溃", Met: false, Evidence: "瘦身模拟器上看不出问题"}}})
		return true
	}); err != nil {
		t.Fatal(err)
	}
	reviewTask(t, s, todo.ID, map[string]any{"verdict": reviewAccepted, "note": "看过了",
		"checks": completeReviewChecks(todoNow(s, todo.ID))})
	s.tasks.outcomeRuns.Wait()
}

// With lessons on, a task accepted after a rework round teaches its project: the model reads the rework, its unmet
// criterion and the reply, and the lessons of a known kind go into the project's memory.jsonl with their source and
// time. The next new Agent in the project gets them after the project's own block.
func TestTaskLessonsLearnedFromAReworkedTask(t *testing.T) {
	s, f, todo := lessonsEnv(t, true)
	acceptAfterRework(t, s, todo)
	asked := lessonsAsked(f)
	if len(asked) != 1 {
		t.Fatalf("the lessons model was asked %d times, want once", len(asked))
	}
	for _, want := range []string{"横屏还会崩，先在原版模拟器上复现", "没达到：横屏不再崩溃（瘦身模拟器上看不出问题）", "rework · 第 1 轮：", "注意 iPad 模拟器要用原版的"} {
		if !strings.Contains(asked[0].User, want) {
			t.Fatalf("the model's input lacks %q:\n%s", want, asked[0].User)
		}
	}
	live := kbEng(t, s).ProjectLessons("天气-app").Live
	if len(live) != 2 {
		t.Fatalf("lessons = %+v, want the two of a known kind", live)
	}
	for _, l := range live {
		if l.Type != kb.ProjectMemoryLesson || l.TodoID != todo.ID || l.Verification != kb.ProjectMemoryAccepted || l.Seen != 1 ||
			l.RecordedAt == "" || l.LastSeenAt == "" || !slices.Equal(l.Sources, []string{todo.ID}) {
			t.Fatalf("lesson provenance = %+v", l)
		}
	}
	got := s.projectContext(context.Background(), "box", "/code/weather")
	block := `<persona-context kind="context" title="项目 · 天气 App · 经验" url="">`
	at := strings.Index(got, block)
	if at < 0 || !strings.HasPrefix(got, `<persona-context kind="context" title="项目 · 天气 App · 方向记忆"`) ||
		!strings.Contains(got[:at], "· accepted") ||
		!strings.Contains(got[at:], "- 该知道的背景：登录页要在 iPad 原版模拟器上复现，瘦身的复现不了。") ||
		!strings.Contains(got[at:], "- 反复出现的错误：改完布局先跑横屏截图测试再交。") {
		t.Fatalf("project context = %q", got)
	}
	// The same completion is never learned from twice, whatever calls it again.
	s.learnTaskLessons(context.Background(), todo, *todoNow(s, todo.ID).DoneAt)
	if n := len(lessonsAsked(f)); n != 1 {
		t.Fatalf("a completion already learned from asked the model again (%d)", n)
	}
}

// The lessons read an Agent's last turn as before #25023: its last text, a line that only leads into tool calls
// included. Only the outcome passes such a line over, and the outcome model in the same acceptance does not get it.
func TestTaskLessonsReadTheTurnsLastText(t *testing.T) {
	const leadIn = "Let me check what's left in the scratch directory before deleting it:"
	s, f, todo := lessonsEnv(t, true)
	f.setItems(proto.Item{Kind: proto.KindText, Role: "user", Text: "清理一下临时目录"},
		proto.Item{Kind: proto.KindText, Role: "assistant", Text: outcomeReply},
		proto.Item{Kind: proto.KindToolUse, Role: "assistant", ToolName: "Bash", Text: "ls /tmp/scratch"},
		proto.Item{Kind: proto.KindText, Role: "assistant", Text: leadIn},
		proto.Item{Kind: proto.KindToolUse, Role: "assistant", ToolName: "Bash", Text: "rm -r /tmp/scratch"})
	acceptAfterRework(t, s, todo)
	asked := lessonsAsked(f)
	if len(asked) != 1 || !strings.Contains(asked[0].User, leadIn) || strings.Contains(asked[0].User, "注意 iPad 模拟器要用原版的") {
		t.Fatalf("lessons model asked %d times, want the turn's last text:\n%v", len(asked), asked)
	}
	f.mu.Lock()
	outcome := append([]modelCall(nil), f.outcomeAsked...)
	f.mu.Unlock()
	if len(outcome) != 1 || strings.Contains(outcome[0].User, leadIn) || !strings.Contains(outcome[0].User, "注意 iPad 模拟器要用原版的") {
		t.Fatalf("outcome model input, want the report before the lead-in:\n%v", outcome)
	}
}

// The model gets a separate, bounded list of the most recently deleted lessons so it can skip a paraphrase.
func TestTaskLessonsShowsRecentDeletionsToTheModel(t *testing.T) {
	s, f, todo := lessonsEnv(t, true)
	e := kbEng(t, s)
	const slug = "天气-app"
	appendTestLesson(t, e, slug, "lesson-live", kb.LessonImprovement, "Run a focused check first.", time.Now())
	if _, err := e.UpdateProjectLessons(slug, func(kb.ProjectLessons) ([]kb.ProjectMemoryRecord, error) {
		var records []kb.ProjectMemoryRecord
		for i := range 13 {
			id := fmt.Sprintf("lesson-before-delete-%d", i)
			text := fmt.Sprintf("Check device layout %d before handing in.", i)
			records = append(records,
				kb.ProjectMemoryRecord{ID: id, Type: kb.ProjectMemoryLesson, Kind: kb.LessonImprovement, Conclusion: text},
				kb.ProjectMemoryRecord{ID: fmt.Sprintf("lesson-deleted-%d", i), Type: kb.ProjectMemoryLessonRetired,
					SupersedesID: id, Kind: kb.LessonImprovement, Conclusion: text})
		}
		return records, nil
	}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.lessons = `{"lessons":[
		{"kind":"improvement","text":"Check the device layout before handoff.","same_as":"lesson-deleted-0"},
		{"kind":"improvement","text":"Include the test result with the handoff.","same_as":""}]}`
	f.mu.Unlock()
	acceptAfterRework(t, s, todo)
	asked := lessonsAsked(f)
	if len(asked) != 1 {
		t.Fatalf("the lessons model was asked %d times, want once", len(asked))
	}
	call := asked[0]
	if !strings.Contains(call.System, "哪怕换了说法，也不要输出这条经验") {
		t.Fatalf("the model's instructions do not say to omit paraphrases of deleted lessons:\n%s", call.System)
	}
	known, deleted, ok := strings.Cut(call.User, "用户已删除、不应重新学习的经验：")
	if !ok || !strings.Contains(known, "[lesson-live]") || strings.Contains(known, "[lesson-deleted-") || strings.Contains(deleted, "[lesson-live]") {
		t.Fatalf("the model's input does not separate live and deleted lessons:\n%s", call.User)
	}
	if strings.Count(deleted, "[lesson-deleted-") != 12 || strings.Contains(deleted, "[lesson-deleted-0]") ||
		!strings.Contains(deleted, "[lesson-deleted-12] improvement：Check device layout 12 before handing in.") {
		t.Fatalf("the model's input does not contain the twelve newest tombstones:\n%s", deleted)
	}
	// The write still checks tombstones beyond the prompt's limit.
	live := e.ProjectLessons(slug).Live
	if len(live) != 2 || live[0].Conclusion != "Include the test result with the handoff." || live[1].ID != "lesson-live" {
		t.Fatalf("live = %+v, want the unrelated new lesson and the existing live lesson", live)
	}
}

// Off (the default) nothing runs: no model call, no lesson, and the next Agent's context is what it was, even when the
// project has lessons from before.
func TestTaskLessonsOffLearnsAndHandsOutNothing(t *testing.T) {
	s, f, todo := lessonsEnv(t, false)
	ctx := context.Background()
	acceptAfterRework(t, s, todo)
	if n := len(lessonsAsked(f)); n != 0 {
		t.Fatalf("lessons off asked the model %d times", n)
	}
	e := kbEng(t, s)
	if l := e.ProjectLessons("天气-app"); len(l.IDs) != 0 {
		t.Fatalf("lessons off wrote %+v", l)
	}
	before := s.projectContext(ctx, "box", "/code/weather")
	appendTestLesson(t, e, "天气-app", "lesson-old-1", kb.LessonImprovement, "先跑单个测试。", time.Now())
	if after := s.projectContext(ctx, "box", "/code/weather"); after != before || strings.Contains(after, "先跑单个测试") {
		t.Fatalf("lessons off changed the context:\nbefore %q\nafter  %q", before, after)
	}
	// Turned on, the same lesson is handed out.
	setSettings(t, s, func(v *Settings) { v.TaskLessons = new(true) })
	if on := s.projectContext(ctx, "box", "/code/weather"); !strings.HasPrefix(on, before) || !strings.Contains(on, "- 更好的做法：先跑单个测试。") {
		t.Fatalf("lessons on: %q", on)
	}
}

// A task accepted at once, in time, with nothing asked of the owner has nothing to learn: no model call.
func TestTaskLessonsSmoothAcceptanceMakesNoModelCall(t *testing.T) {
	s, f, todo := lessonsEnv(t, true)
	reviewTask(t, s, todo.ID, map[string]any{"verdict": reviewAccepted, "note": "看过了", "checks": completeReviewChecks(todo)})
	s.tasks.outcomeRuns.Wait()
	if n := len(lessonsAsked(f)); n != 0 {
		t.Fatalf("a smooth acceptance asked the lessons model %d times", n)
	}
	if l := kbEng(t, s).ProjectLessons("天气-app"); len(l.IDs) != 0 {
		t.Fatalf("lessons = %+v", l)
	}
}

// Without a model nothing is learned: no lesson is invented from the story itself.
func TestTaskLessonsWithoutAModelInventNothing(t *testing.T) {
	s, f, todo := lessonsEnv(t, true)
	f.mu.Lock()
	f.lessons = ""
	f.mu.Unlock()
	acceptAfterRework(t, s, todo)
	if n := len(lessonsAsked(f)); n != 1 {
		t.Fatalf("model asked %d times", n)
	}
	if l := kbEng(t, s).ProjectLessons("天气-app"); len(l.IDs) != 0 {
		t.Fatalf("a failed model call wrote %+v", l)
	}
}

// Pure lesson planning/ordering/staleness/bounds checks live in server/internal/kb/project_lessons_test.go.

// Only a lesson of a known kind with text is kept, each text once, at most three; one that would carry a credential is
// dropped rather than stored.
func TestTidyLessons(t *testing.T) {
	var r lessonsReply
	if err := json.Unmarshal([]byte(`{"lessons":[
		{"kind":"improvement","text":"  Run the focused test\nfirst. ","same_as":" lesson-a "},
		{"kind":"improvement","text":"run the focused test first"},
		{"kind":"rule","text":"Not a kind."},
		{"kind":"missing_context","text":"Use API_KEY=sk-abcdefghijklmnopqrstuvwx for staging."},
		{"kind":"wasted_step","text":""},
		{"kind":"wasted_step","text":"Skip the full rebuild."},
		{"kind":"repeated_mistake","text":"Check the landscape layout."},
		{"kind":"missing_context","text":"A fourth lesson."}]}`), &r); err != nil {
		t.Fatal(err)
	}
	got := tidyLessons(r)
	if len(got) != 3 || got[0] != kb.NewFoundLesson("improvement", "Run the focused test first.", "lesson-a") ||
		got[1].Text() != "Skip the full rebuild." || got[2].Text() != "Check the landscape layout." {
		t.Fatalf("tidy = %+v", got)
	}
}

// The lessons of a continued to-do's stretch of work start after its earlier acceptance; friction is read from them.
func TestLessonReviewsAndFriction(t *testing.T) {
	t0 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	v := Supervision{Reviews: []TaskReview{
		{At: t0, Verdict: reviewRework, Round: 1},
		{At: t0.Add(time.Hour), Verdict: reviewAccepted},
		{At: t0.Add(2 * time.Hour), Verdict: reviewAccepted},
	}}
	list, since := lessonReviews(v)
	if len(list) != 1 || !since.Equal(t0.Add(time.Hour)) {
		t.Fatalf("reviews = %+v since %v", list, since)
	}
	if lessonFriction(list, nil, since, 0) {
		t.Fatal("a rework before the earlier acceptance counted for this stretch")
	}
	brief := &TaskBrief{ExpectNow: 30, ActualMinutes: 59}
	if lessonFriction(list, brief, since, 0) {
		t.Fatal("under twice the estimate is not friction")
	}
	brief.ActualMinutes = 60
	if !lessonFriction(list, brief, since, 0) {
		t.Fatal("twice the estimate is friction")
	}
	scope := &TaskBrief{Log: []BriefEvent{{At: t0.Add(90 * time.Minute), Kind: briefEventScope, Change: "drop iPad"}}}
	if !lessonFriction(list, scope, since, 0) || lessonFriction(list, scope, t0.Add(100*time.Minute), 0) {
		t.Fatal("a scope change counts only within the stretch")
	}
	if !lessonFriction(list, nil, since, 1) {
		t.Fatal("an answer of the owner is friction")
	}
	if !lessonFriction([]TaskReview{{Verdict: reviewAccepted, Checks: []ReviewCheck{{Criterion: "x", Met: false}}}}, nil, time.Time{}, 0) {
		t.Fatal("a criterion not met is friction")
	}
}

// The project page's lessons: listed for the owner's apps only, corrected and deleted there. A correction keeps the
// lesson's count and sources and marks it edited; a deletion is not learned again; a stale page's change is refused
// with the lessons as they are now.
func TestProjectLessonRoutes(t *testing.T) {
	s, _, _ := lessonsEnv(t, true)
	e := kbEng(t, s)
	appendTestLesson(t, e, "天气-app", "lesson-a", kb.LessonMissingContext, "Ask which account to use.", time.Now())
	appendTestLesson(t, e, "天气-app", "lesson-b", kb.LessonWastedStep, "Skip the full rebuild.", time.Now().Add(-100*24*time.Hour))
	path := "/api/v1/kb/projects/" + "天气-app" + "/lessons"
	if w := serveAs(s, "read", http.MethodGet, path, ""); w.Code != http.StatusForbidden {
		t.Fatalf("a read-only device got %d", w.Code)
	}
	var view struct {
		Enabled bool         `json:"enabled"`
		Lessons []lessonView `json:"lessons"`
		Code    string       `json:"code"`
	}
	read := func(code int, method, path, body string) {
		t.Helper()
		w := serve(s, method, path, body)
		if w.Code != code {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, code)
		}
		view.Lessons, view.Code = nil, ""
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
	read(http.StatusOK, http.MethodGet, path, "")
	if !view.Enabled || len(view.Lessons) != 2 || view.Lessons[0].ID != "lesson-a" || view.Lessons[0].Stale ||
		!view.Lessons[1].Stale || view.Lessons[0].Sources[0].TodoID != "todo-old" {
		t.Fatalf("list = %+v", view)
	}
	read(http.StatusOK, http.MethodPut, path+"/lesson-a", `{"text":"Ask the owner which account to use first."}`)
	edited := view.Lessons[0]
	if edited.ID == "lesson-a" || edited.Text != "Ask the owner which account to use first." || !edited.Edited || edited.Seen != 1 ||
		edited.Kind != kb.LessonMissingContext {
		t.Fatalf("edited = %+v", edited)
	}
	read(http.StatusConflict, http.MethodPut, path+"/lesson-a", `{"text":"An edit from an old page."}`)
	if view.Code != "lesson_changed" || len(view.Lessons) != 2 || view.Lessons[0].ID != edited.ID {
		t.Fatalf("stale edit = %+v", view)
	}
	if w := serve(s, http.MethodPut, path+"/"+edited.ID, `{"text":"  "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("an empty edit got %d", w.Code)
	}
	if w := serve(s, http.MethodDelete, path+"/lesson-none", ""); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown lesson got %d", w.Code)
	}
	read(http.StatusOK, http.MethodDelete, path+"/"+edited.ID, "")
	if len(view.Lessons) != 1 || view.Lessons[0].ID != "lesson-b" {
		t.Fatalf("after delete = %+v", view)
	}
	cur := e.ProjectLessons("天气-app")
	if len(cur.Retired) != 1 {
		t.Fatalf("after delete: found %d tombstones, want one", len(cur.Retired))
	}
	for _, tc := range []struct {
		name, text, sameAs string
	}{
		{name: "edited text", text: "ask the owner, which account to use first"},
		{name: "original text", text: "Ask which account to use."},
		{name: "tombstone ID", text: "Confirm the account before starting.", sameAs: cur.Retired[0].ID},
		{name: "edited ID", text: "Confirm the account before starting.", sameAs: edited.ID},
		{name: "original ID", text: "Confirm the account before starting.", sameAs: "lesson-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			found := []kb.FoundLesson{kb.NewFoundLesson(kb.LessonMissingContext, tc.text, tc.sameAs)}
			if again := kb.PlanLessons(cur, "todo-new", kb.LessonKeyForCompletion("todo-new", now), now, found); len(again) > 0 {
				t.Fatalf("a deleted lesson came back: %+v", again)
			}
		})
	}
	if w := serve(s, http.MethodGet, "/api/v1/kb/projects/no-such-project/lessons", ""); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown project got %d", w.Code)
	}
}
