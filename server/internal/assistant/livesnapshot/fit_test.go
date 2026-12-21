package livesnapshot

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

const snapshotBudget = 6000

var fitNow = time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)

func fitSnapshot(s prompts.Snapshot) string { return Fit(s, snapshotBudget) }

func runes(s string) int { return utf8.RuneCountInString(s) }

func allSnapshotSections() prompts.Snapshot {
	return prompts.Snapshot{
		Now: fitNow, Zone: "UTC",
		Notified:         []prompts.SnapshotNotified{{At: fitNow, Title: "Recent notice"}},
		Waiting:          []prompts.SnapshotAgent{{Label: "Waiting agent"}},
		Routines:         []prompts.SnapshotRoutine{{Label: "Daily check"}},
		FollowingEnabled: true,
		Following:        []prompts.SnapshotFollowing{{Title: "Inbox follow-up"}}, FollowingTotal: 1,
		Followups:       []prompts.SnapshotFollowup{{Label: "Reminder", At: fitNow}},
		KB:              "Reference notes\n",
		Asked:           []prompts.SnapshotAsked{{TodoID: "todo_question", Question: "Choose a date"}},
		Unaccepted:      []prompts.SnapshotAccept{{Title: "Review", Since: fitNow}},
		OpenTodos:       []prompts.SnapshotOpenTodo{{ID: "todo_example", Title: "Example"}},
		OpenTodosLoaded: true, OpenTodosTotal: 1,
		Tasks:     []prompts.SnapshotTask{{ID: "todo_example", Title: "Example", Unstarted: true}},
		Approvals: []prompts.SnapshotApproval{{ID: "todo_approval", Title: "Approval"}},
	}
}

// Every section the template can leave out is in the order fitSnapshot goes by, and leaving it out shows: a new
// SnapshotOmit field the order forgets, or the template ignores, fails here.
func TestFitSnapshotCoversEverySection(t *testing.T) {
	full := allSnapshotSections()
	var all prompts.SnapshotOmit
	for _, omit := range snapshotOmits {
		before := all
		omit(&all)
		if all == before {
			t.Error("an entry of snapshotOmits leaves nothing out")
		}
		one := prompts.SnapshotOmit{}
		omit(&one)
		s := full
		s.Omit = one
		if prompts.RenderSnapshot(s) == prompts.RenderSnapshot(full) {
			t.Errorf("the template ignores %+v (or the fixture does not reach its section)", one)
		}
	}
	v := reflect.ValueOf(all)
	for i := range v.NumField() {
		if !v.Field(i).Bool() {
			t.Errorf("SnapshotOmit.%s is in no entry of snapshotOmits", v.Type().Field(i).Name)
		}
	}
}

// The last section left out is the one that makes it fit: it renders, it does not fall through to the cut (#3203:
// the cut sliced past the end of a short block and panicked).
func TestFitSnapshotWhenTheLastOmitFits(t *testing.T) {
	approvals := make([]prompts.SnapshotApproval, 40)
	for i := range approvals {
		approvals[i] = prompts.SnapshotApproval{ID: "todo_9", Title: strings.Repeat("上线新版发布流程", 25), Stage: "CI 绿", Gate: "等你点头"}
	}
	s := prompts.Snapshot{Now: fitNow, Zone: "UTC", Approvals: approvals}
	got := fitSnapshot(s)
	if n := runes(got); n > snapshotBudget {
		t.Fatalf("%d characters, the budget is %d", n, snapshotBudget)
	}
	if !strings.Contains(got, "- 等用户点头才能上线的（40 件；合到一起一次列给用户批，别一件件问）：这份快照放不下") {
		t.Fatalf("the approvals were not left out with their count:\n%s", got)
	}
	if strings.Contains(got, strings.TrimSpace(prompts.SnapshotCut())) {
		t.Fatalf("it fits once the approvals are out, but it was cut:\n%s", got)
	}
}

// What no section can be left out of is cut, within the budget with the line that says so, at a rune boundary; the
// agents waiting for the user, which come first, stay.
func TestFitSnapshotCutsWhatCannotBeLeftOut(t *testing.T) {
	long := strings.Repeat("等你决定先发哪个版本", 800) // 8000 characters
	for name, s := range map[string]prompts.Snapshot{
		"needs you": {Now: fitNow, Zone: "UTC",
			Needs:    []prompts.SnapshotAgent{{Label: "assistant › a", Machine: "m", Session: "s1", Line: "在等你"}},
			Awaiting: []prompts.SnapshotAgent{{Label: "assistant › b", Machine: "m", Session: "s2", Line: long}}},
		"one line": {Now: fitNow, Zone: "UTC", Needs: []prompts.SnapshotAgent{{Label: "assistant › a", Machine: "m", Session: "s1", Line: long}}},
	} {
		got := fitSnapshot(s)
		if n := runes(got); n > snapshotBudget {
			t.Errorf("%s: %d characters, the budget is %d", name, n, snapshotBudget)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: cut inside a character", name)
		}
		if !strings.HasSuffix(got, "\n"+prompts.SnapshotCut()) {
			t.Errorf("%s: does not end with the line saying it was cut:\n%s", name, got)
		}
		if !strings.Contains(got, "session_id=s1") {
			t.Errorf("%s: the agent waiting for the user was cut:\n%s", name, got)
		}
	}
}

func TestFitSnapshotHardCutKeepsOpenTodoCountAndEntrance(t *testing.T) {
	s := prompts.Snapshot{
		Now: fitNow, Zone: "UTC", OpenTodosLoaded: true, OpenTodosTotal: 26,
		Needs: []prompts.SnapshotAgent{{Label: "waiting agent", Machine: "m", Session: "s1", Line: strings.Repeat("urgent detail ", 1000)}},
	}
	got := fitSnapshot(s)
	if n := runes(got); n > snapshotBudget {
		t.Fatalf("snapshot has %d characters, budget is %d", n, snapshotBudget)
	}
	if !strings.HasSuffix(got, "\n"+prompts.SnapshotCut()) {
		t.Fatalf("fixture did not exercise the hard cut:\n%s", got)
	}
	if !strings.Contains(got, "开放任务：共 26 件（完整列表用 task_list）") {
		t.Fatalf("the hard cut lost the protected open-todo summary:\n%s", got)
	}
}

// fitSnapshot gets the cached snapshot's lists, which every message renders at the same time: it changes none of
// them.
func TestFitSnapshotLeavesTheCachedSnapshotAlone(t *testing.T) {
	cached := allSnapshotSections()
	before := allSnapshotSections()
	cached.KB = strings.Repeat(cached.KB, 500)
	before.KB = cached.KB
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { fitSnapshot(cached) })
	}
	wg.Wait()
	if !reflect.DeepEqual(cached, before) {
		t.Fatal("fitting changed the cached snapshot")
	}
}

func TestFitSnapshotFoldsUnstartedBeforeKnowledgeAndRoutines(t *testing.T) {
	base := prompts.Snapshot{Now: fitNow, Zone: "UTC", OpenTodosLoaded: true, OpenTodosTotal: 4,
		KB: "Reference notes\n", Routines: []prompts.SnapshotRoutine{{Label: "Daily check", Rule: "09:00"}},
		Tasks: []prompts.SnapshotTask{{ID: "todo_working", Title: "Current work", State: "Working"}}, UnstartedHidden: 3}
	want := prompts.RenderSnapshot(base)
	snap := base
	snap.UnstartedHidden = 2
	snap.Tasks = append(slices.Clone(base.Tasks), prompts.SnapshotTask{ID: "todo_preview", Title: "Optional work", Unstarted: true})
	snap.OpenTodos = []prompts.SnapshotOpenTodo{{ID: "todo_preview", Title: "Optional work"}}
	if got := Fit(snap, runes(want)); got != want {
		t.Fatalf("expected only the unstarted preview to be folded:\n%s\nwant:\n%s", got, want)
	}
}

func TestFitSnapshotLeavesASmallSnapshotAlone(t *testing.T) {
	s := prompts.Snapshot{Now: fitNow, Zone: "Asia/Shanghai",
		Needs:    []prompts.SnapshotAgent{{Label: "assistant › a", Machine: "build-1", Session: "s1", Line: "在等"}},
		Routines: []prompts.SnapshotRoutine{{Label: "早报", Rule: "每天 09:00"}}, RoutinesTotal: 1}
	if got, want := fitSnapshot(s), prompts.RenderSnapshot(s); got != want {
		t.Fatalf("a snapshot under the budget changed:\n%s\nwant\n%s", got, want)
	}
}

func TestSnapshotDoneAndMutedStayCounts(t *testing.T) {
	s := prompts.Snapshot{Now: fitNow, Zone: "Asia/Shanghai",
		Needs:    []prompts.SnapshotAgent{{Label: "等你批准发布", Machine: "build-1", Session: "need-1", Line: "可以合并吗"}},
		Awaiting: []prompts.SnapshotAgent{{Label: "看过还没回复", Machine: "build-1", Session: "wait-1", Line: "选哪个方案"}},
		Done:     []prompts.SnapshotAgent{{Label: "已经修完的登录问题", Machine: "build-2", Session: "done-1", Line: "测试通过"}},
		Muted:    []prompts.SnapshotAgent{{Label: "已经屏蔽的巡检", Machine: "build-3", Session: "mute-1", Line: "没有新事"}},
		Working:  []prompts.SnapshotAgent{{Label: "后台在跑的编译", Machine: "build-4", Session: "work-1", Ultracode: "on"}}}
	got := fitSnapshot(s)
	for _, want := range []string{
		"- Agents：需要你 1 个，完成未看 0 个，工作中 1 个（详情用 agents_list）",
		"  - 做完的（24 小时内）：1 个，agents_list state=done 查",
		"  - 已屏蔽（用户关了它们的通知，上面的数不算它们；别主动提，问到再说）：1 个，agents_list state=muted 查",
		"等你批准发布", "看过还没回复", "可以合并吗", "选哪个方案",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"已经修完的登录问题", "已经屏蔽的巡检", "后台在跑的编译", "  - 工作中：", "done-1", "mute-1", "work-1", "测试通过", "没有新事"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("done, muted or working details stayed in an under-budget snapshot (%q):\n%s", unwanted, got)
		}
	}
}

// The recently notified line is the first thing left out over the budget, and nothing waiting for the owner goes
// before it.
func TestFitSnapshotLeavesRecentlyNotifiedOutFirst(t *testing.T) {
	notified := []prompts.SnapshotNotified{{At: fitNow, Level: "P1", Title: strings.Repeat("a", 60)}, {At: fitNow, Level: "P0", Title: strings.Repeat("b", 60)}}
	s := prompts.Snapshot{Now: fitNow, Zone: "UTC",
		Needs: []prompts.SnapshotAgent{{Label: "等你批准发布", Machine: "build-1", Session: "need-1", Line: "可以合并吗"}},
		KB:    "知识库条目\n"}
	without := runes(prompts.RenderSnapshot(s))
	s.KB = strings.Repeat("知", snapshotBudget-without-120) + "\n" // just under the budget without the line, over with it
	if n := runes(prompts.RenderSnapshot(s)); n > snapshotBudget {
		t.Fatalf("fixture is over the budget without the line (%d)", n)
	}
	s.Notified, s.NotifiedTotal = notified, 2
	if n := runes(prompts.RenderSnapshot(s)); n <= snapshotBudget {
		t.Fatalf("fixture has to be over the budget with the line (%d)", n)
	}
	got := fitSnapshot(s)
	if runes(got) > snapshotBudget {
		t.Fatalf("not fitted: %d characters", runes(got))
	}
	for _, want := range []string{"- 最近通知过用户的：2 条，没列出", "  - 需要你：", "可以合并吗", "- 知识库（kb_get 看详情）：", "知知知知"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "aaaa") || strings.Contains(got, "放不下") {
		t.Errorf("the line was kept whole, or something else was left out first:\n%s", got)
	}
}

// At the budget's edge, to the character: the count is kept when it fits, and when even it does not, it goes and
// nothing of higher priority is touched (no other section left out, no cut); and the count is never longer than the
// line it stands for, whatever that line is.
func TestRecentlyNotifiedOmissionAtTheBudgetEdge(t *testing.T) {
	base := prompts.Snapshot{Now: fitNow, Zone: "UTC",
		Needs:  []prompts.SnapshotAgent{{Label: "等你批准发布", Machine: "build-1", Session: "need-1", Line: "可以合并吗"}},
		Missed: []prompts.SnapshotMiss{{At: fitNow, Label: "早报", Why: "模型不可用"}}, MissedTotal: 1,
		Routines: []prompts.SnapshotRoutine{{Label: "早报", Rule: "每天 09:00"}}, RoutinesTotal: 1}
	withKB := func(extra int) prompts.Snapshot {
		s := base
		s.KB = strings.Repeat("知", max(extra, 0)) + "\n"
		return s
	}
	oneChar := []prompts.SnapshotNotified{{At: fitNow, Title: "x"}} // no level, the shortest line there is
	full := withKB(0)
	full.Notified, full.NotifiedTotal = oneChar, 1
	omitted := full
	omitted.Omit.Notified = true
	if f, o := runes(prompts.RenderSnapshot(full)), runes(prompts.RenderSnapshot(omitted)); o >= f {
		t.Fatalf("the omitted form (%d characters) is not shorter than the line it stands for (%d)", o, f)
	}
	for _, n := range []prompts.SnapshotNotified{{At: fitNow, Title: "x"}, {At: fitNow, Level: "P0", Title: strings.Repeat("长", 60), Held: true}} {
		l := full
		l.Notified, l.NotifiedTotal = []prompts.SnapshotNotified{n}, 1
		o := l
		o.Omit.Notified = true
		if runes(prompts.RenderSnapshot(o)) >= runes(prompts.RenderSnapshot(l)) {
			t.Errorf("the omitted form is not shorter for %+v", n)
		}
	}
	// Room left, in characters, with the count and with nothing, for a knowledge-base filler of k characters.
	baseSize := runes(prompts.RenderSnapshot(withKB(0)))
	countOnly := runes(prompts.RenderSnapshot(omitted)) - baseSize // what the count adds
	if countOnly <= 0 {
		t.Fatalf("the count adds %d characters", countOnly)
	}
	fill := snapshotBudget - baseSize // filler that makes the snapshot exactly the budget, without the line
	check := func(name string, extra int, wantCount bool) {
		t.Helper()
		s := withKB(extra)
		s.Notified, s.NotifiedTotal = oneChar, 1
		got := fitSnapshot(s)
		if n := runes(got); n > snapshotBudget {
			t.Errorf("%s: %d characters, over the budget", name, n)
		}
		if has := strings.Contains(got, "- 最近通知过用户的：1 条，没列出"); has != wantCount {
			t.Errorf("%s: the count is there = %v, want %v:\n%s", name, has, wantCount, got)
		}
		if strings.Contains(got, "「x」") || strings.Contains(got, `"x"`) {
			t.Errorf("%s: the title is listed:\n%s", name, got)
		}
		for _, higher := range []string{"  - 需要你：", "可以合并吗", "没成功的定时任务", "- 每天的定时任务：早报", "- 知识库（kb_get 看详情）：\n"} {
			if !strings.Contains(got, higher) {
				t.Errorf("%s: higher-priority %q is gone:\n%s", name, higher, got)
			}
		}
		if strings.Contains(got, "放不下") || strings.Contains(got, "快照到此截断") {
			t.Errorf("%s: something was left out or cut:\n%s", name, got)
		}
	}
	// The count (countOnly characters) just fits.
	check("count fits exactly", fill-countOnly, true)
	// One character more of the others: the count no longer fits, so it goes whole and the rest is untouched.
	check("count over by one", fill-countOnly+1, false)
	// Without the line the snapshot is exactly the budget: still untouched.
	check("no room at all", fill, false)
	// With room to spare the line itself is not omitted.
	s := withKB(0)
	s.Notified, s.NotifiedTotal = oneChar, 1
	if got := fitSnapshot(s); !strings.Contains(got, `"x"`) {
		t.Errorf("a snapshot with room lost its line:\n%s", got)
	}
}
