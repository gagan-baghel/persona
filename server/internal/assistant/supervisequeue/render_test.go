package supervisequeue

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("..", "testdata", "prompts", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if got == "" {
			t.Fatal("refusing to replace a golden with an empty render")
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (UPDATE_GOLDEN=1 writes it)", name, err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}

// A report its Agent makes and the end of the same turn are one entry of one message: the stop entry says what the
// Agent reported, with its words and evidence, and the report has no entry of its own.
func TestJoinTurnReportsMakesOneEntry(t *testing.T) {
	list := []prompts.SuperviseEntry{
		{ID: "todo_a", Title: "修登录", Kind: "report", Report: "done", Said: "PR 已合并", Evidence: []string{"https://example.com/pr/1"}, Session: "s1"},
		{ID: "todo_b", Title: "别的任务", Kind: "stalled", Minutes: 30},
		{ID: "todo_a", Title: "修登录", Kind: "unjudged", Detail: "判定模型出错", Last: "做完了", Session: "s1", Evidence: []string{"criterion 1"}},
	}
	got := JoinTurnReports(list)
	if len(got) != 2 || got[0].ID != "todo_b" || got[1].Kind != "unjudged" || got[1].Reported != "done" ||
		got[1].Said != "PR 已合并" || len(got[1].Evidence) != 2 || got[1].Last != "做完了" {
		t.Fatalf("joined = %+v", got)
	}
	if list[0].Kind != "report" || len(list[2].Evidence) != 1 {
		t.Fatalf("the caller's entries changed: %+v", list)
	}
	text := prompts.RenderSupervise(prompts.Supervise{Entries: got})
	if strings.Count(text, "todo_a") != 1 || !strings.Contains(text, "停下前它主动向你汇报说做完了（同一轮，合成这一条）") ||
		!strings.Contains(text, "它说：\n   PR 已合并") {
		t.Fatalf("message:\n%s", text)
	}

	// Another session's report, or a report with no stop, stays an entry of its own.
	alone := []prompts.SuperviseEntry{
		{ID: "todo_a", Kind: "report", Report: "question", Session: "s2"},
		{ID: "todo_a", Kind: "idle", Session: "s1"},
		{ID: "todo_c", Kind: "report", Report: "blocked"},
	}
	if got := JoinTurnReports(alone); len(got) != 3 || got[1].Reported != "" {
		t.Fatalf("joined = %+v", got)
	}
}

func TestNativeLoopNoopSortsWithRoutineSignals(t *testing.T) {
	entries := SortEntries([]prompts.SuperviseEntry{
		{Kind: "loop_noop"},
		{Kind: "decide"},
		{Kind: "review"},
		{Kind: "no_progress"},
	})
	var kinds []string
	for _, entry := range entries {
		kinds = append(kinds, entry.Kind)
	}
	want := []string{"decide", "review", "loop_noop", "no_progress"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("digest order = %v, want %v", kinds, want)
	}
}

func TestGoldenSupervise(t *testing.T) {
	golden(t, "supervise.digest", prompts.RenderSupervise(prompts.Supervise{Entries: SortEntries([]prompts.SuperviseEntry{
		{ID: "todo_1", Title: "修登录崩溃", Kind: "review", Detail: "PR 已合并", DoneWhen: []string{"PR 合并到 master", "浅色 / 深色截图贴进 PR"},
			Machine: "box", Session: "a1b2c3d4", Last: "修好了，PR https://github.com/o/r/pull/901 已合并", Link: "https://hub.example.com/todos?id=todo_1",
			Review: &prompts.SuperviseReviewed{State: "clean", Count: 1, Findings: "1. P2 login/view.swift:12 变量名可以更清楚"}},
		{ID: "todo_2", Title: "部署 hub", Kind: "idle", Detail: "要用户决定：两种走法选一个", Machine: "box", Round: 1, Last: "A 先灰度，B 直接全量。选哪个？",
			Closeout: &prompts.SuperviseCloseout{Status: "blocked", Waiting: "用户选走法", Merged: "yes", Deployed: "no",
				Did: []string{"部署脚本加了灰度开关"}, Artifacts: []string{"pr https://github.com/o/r/pull/902"}, Verified: "untested", Missing: "选 A 还是 B", CheckedMerged: "yes", CheckedDeployed: "no"}},
		{ID: "todo_3", Title: "整理材料", Kind: "needs_you", Minutes: 4, Quiet: true, Ask: "- 用哪个分支？（选项：main / dev）"},
		{ID: "todo_4", Title: "跑 UI 测试", Kind: "stalled", Minutes: 35, Detail: "在等编译"},
		{ID: "todo_5", Title: "迁移数据库", Kind: "report", Report: "question", Said: "要不要先停写？\n停写约 2 分钟", Step: 2, Steps: 4,
			Evidence: []string{"https://github.com/o/r/pull/902"}, Machine: "box", Session: "e5f6a7b8"},
		{ID: "todo_6", Title: "整理文档", Kind: "report", Report: "progress", Said: "写完了一半"},
		// #2570: a start whose tab the computer keeps, one that failed for good (its launcher could not start there, with
		// the others it may retry with, #10365), one that started after a retry
		{ID: "todo_7", Title: "修崩溃", Kind: "failed", Machine: "box", KeptUntil: "10:12", Question: "[oh-my-zsh] Would you like to update? [Y/n]",
			Screen: "Last login: Mon Nov  9 22:01:13 on ttys004\n[oh-my-zsh] Would you like to update? [Y/n]", RetriesLeft: 3},
		{ID: "todo_8", Title: "跑基准", Kind: "failed", Detail: "终端运行不了「work」", RetryWith: []string{"claude"}, Machine: "box"},
		{ID: "todo_9", Title: "整理日志", Kind: "started", Detail: "新标签里的 shell 停在一个提问上", Machine: "box"},
		// #3618: nobody works on it any more: closed after a model error, closed, its computer away
		{ID: "todo_10", Title: "升级依赖", Kind: "orphaned", Orphan: "error", Detail: "API Error: 400 prompt is too long", Machine: "box", Session: "c3d4e5f6",
			Last: "API Error: 400 prompt is too long", DoneWhen: []string{"CI 通过"}},
		{ID: "todo_11", Title: "清理旧分支", Kind: "orphaned", Orphan: "closed", Machine: "box", Session: "d4e5f6a7", Last: "删了 12 个，还剩 3 个要确认"},
		{ID: "todo_12", Title: "跑回归", Kind: "orphaned", Orphan: "offline", Machine: "laptop"},
	})}))
	golden(t, "supervise.rework", prompts.RenderSuperviseRework(prompts.SuperviseRework{Round: 1, Max: 2, Note: "补深色截图",
		Checks: []prompts.SuperviseCheck{{Criterion: "PR 合并到 master", Met: true, Evidence: "pull/901 merged"}, {Criterion: "浅色 / 深色截图贴进 PR", Evidence: "只有浅色"}}}))
	golden(t, "supervise.done_when", prompts.RenderTaskDoneWhen([]string{"PR 合并到 master", "线上 hub 已部署并验证"}))
	golden(t, "supervise.task_goal", prompts.RenderTaskGoal([]string{"CI is green", "the fix is merged"}))
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	golden(t, "assistant_snapshot.supervised", prompts.RenderSnapshot(prompts.Snapshot{Now: now, Zone: "UTC", Tasks: []prompts.SnapshotTask{
		{ID: "todo_2", Title: "部署 hub", State: "停着", Health: "等你决定", DoneWhen: 1},
		{ID: "todo_1", Title: "修登录崩溃", State: "已交付·待看", Health: "已交付·待看", DoneWhen: 2},
		{ID: "todo_3", Title: "跑 UI 测试", State: "在做", Health: "卡住 35 分钟"},
		{ID: "todo_4", Title: "迁移数据库", State: "在做", Health: "正常", DoneWhen: 1,
			Reported: &prompts.SnapshotReport{Kind: "progress", Step: 3, Steps: 5, Text: "在跑迁移脚本", At: now.Add(-4 * time.Minute)}},
		{ID: "todo_5", Title: "整理文档", State: "停着", Health: "正常", Reported: &prompts.SnapshotReport{Kind: "question", Text: "放 docs 还是 wiki？"}},
		{ID: "todo_6", Title: "升级依赖", State: "被打断了", Health: "没人在做", Orphan: "error", Machine: "box", Session: "c3d4e5f6", Last: "API Error: 400 prompt is too long"},
		{ID: "todo_7", Title: "清理旧分支", State: "停着", Orphan: "closed"},
		{ID: "todo_8", Title: "跑回归", State: "停着", Orphan: "offline"},
	}}))
}

// The supervision message for the three decision signals, as the supervisor reads it.
func TestGoldenSuperviseDecisions(t *testing.T) {
	d := &prompts.SuperviseDecision{WhyOwner: "irreversible", Question: "Drop the old table?", Recommend: "Drop it", NeverDefault: true,
		Cost: "The disk fills up in two weeks", Background: "From the main conversation, 2026-11-07: “Finish the migration” · Now: migrated, old table still there",
		Options: []prompts.SuperviseOption{{Label: "Drop it", LeadsTo: "the old rows cannot be restored"}, {Label: "Keep it", LeadsTo: "40 GB stay in use"}}}
	golden(t, "supervise.decisions", prompts.RenderSupervise(prompts.Supervise{Decisions: true, Entries: SortEntries([]prompts.SuperviseEntry{
		{ID: "todo_1", Title: "Finish the migration", Kind: "recheck", Minutes: 1500, Decision: d, DoneWhen: []string{"old table gone"}},
		{ID: "todo_2", Title: "Tidy the docs", Kind: "undecidable", Detail: "waits for the user to look"},
		{ID: "todo_3", Title: "Finish the migration", Kind: "owner_cannot_answer", Response: "decide_yourself", Decision: d},
		{ID: "todo_4", Title: "Fix the login crash", Kind: "owner_cannot_answer", Response: "not_what_i_asked",
			Decision: &prompts.SuperviseDecision{WhyOwner: "priority", Question: "Canary or everyone?", Recommend: "Canary",
				Options: []prompts.SuperviseOption{{Label: "Canary", LeadsTo: "10% today"}, {Label: "Everyone", LeadsTo: "all users today"}}}},
		{ID: "todo_5", Title: "Fix the login crash", Kind: "owner_cannot_answer", Response: "explain_first"},
	})}))
}

func TestGoldenSuperviseInbox(t *testing.T) {
	golden(t, "supervise.inbox", prompts.RenderSupervise(prompts.Supervise{Inbox: true, Entries: SortEntries([]prompts.SuperviseEntry{
		{ID: "todo_1", Title: "修登录崩溃", Kind: "inbox", DoneWhen: []string{"PR 合并到 master"}, Machine: "box", Session: "s1",
			Last: "在跑测试", Inbox: &prompts.SuperviseInbox{Item: "lark:f1:12", Title: "客户端发版群", Sender: "陈晓",
				Preview: "登录那个崩溃今天能修好吗？下午要发版", Count: 3}},
		{ID: "todo_2", Title: "写发布说明", Kind: "inbox", Inbox: &prompts.SuperviseInbox{Item: "mail:acc:x:7", Title: "发布说明草稿",
			Preview: "第二段改一下", Count: 1}},
		{ID: "todo_3", Title: "修崩溃的 PR", Kind: "inbox", Inbox: &prompts.SuperviseInbox{Item: "github:pr12", Title: "fix: login crash",
			Sender: "maintainer", Preview: "Please merge current main", Count: 1, URL: "https://github.com/example/repo/pull/12",
			ToAgent: "sent"}},
		{ID: "todo_4", Title: "修另一个 PR", Kind: "inbox", Inbox: &prompts.SuperviseInbox{Item: "github:pr13", Title: "fix: logout",
			Sender: "maintainer", Preview: "One nit", Count: 2, URL: "https://github.com/example/repo/pull/13"}},
	})}))
}

// The supervision message for a parked task whose time came, and the briefing's line for one parked for the owner's
// priority call, as they are read.
func TestGoldenSuperviseParked(t *testing.T) {
	golden(t, "supervise.parked_due", prompts.RenderSupervise(prompts.Supervise{ParkedDue: true, Entries: SortEntries([]prompts.SuperviseEntry{
		{ID: "todo_1", Title: "Redraw the toolbar icons", Kind: "parked_due", DoneWhen: []string{"icons merged"},
			Parked: &prompts.SuperviseParked{Reason: "The design team has to pick the icon set first", WaitingOn: "someone_else",
				Until: "2026-11-14 Sat 09:00", Count: 1, Left: 3}},
		{ID: "todo_2", Title: "Move the reports to the new store", Kind: "parked_due",
			Parked: &prompts.SuperviseParked{Reason: "Whether this goes ahead of the billing work", WaitingOn: "owner_priority",
				Until: "2026-11-12 Thu 18:00", Count: 4, Left: 0}},
	})}))
	golden(t, "routine_facts.parked", prompts.RenderBriefFacts(prompts.BriefFacts{Card: true, Hours: 12, Briefs: []prompts.BriefTask{
		{Date: "2026-11-05", Words: "Move the reports to the new store", Now: "The plan is written", Parked: "Whether this goes ahead of the billing work"},
	}}))
}

// A round's message is the background supervisor's golden message (supervise.background, TestGoldenBackgroundSupervisor)
// with three lines more: the header after the role line, the marker after the level tag and the task's last review
// after its criteria. It is pinned against that golden rather than as a golden of its own: the supervision events'
// size ratchet (prompt_size_ratchet_test.go) counts every supervise.* golden, and a round adds no event text but these
// lines.
func TestGoldenBackgroundSupervisorFresh(t *testing.T) {
	whole, err := os.ReadFile(filepath.Join("..", "testdata", "prompts", "supervise.background.golden"))
	if err != nil {
		t.Fatal(err)
	}
	got := prompts.RenderSupervise(prompts.Supervise{Leader: true, Background: true, Asked: true, AskMinutes: 5, Fresh: true,
		Entries: SortEntries([]prompts.SuperviseEntry{
			{ID: "t1", Title: "修登录崩溃", Kind: "review", Machine: "Mac", Session: "a1b2c3d4", DoneWhen: []string{"PR 合并到 main"}, Last: "做完了，PR 已合并",
				LastReview: &prompts.SuperviseLastReview{Verdict: "rework", At: "11-14 10:20", Note: "补深色截图"}},
			{ID: "t2", Title: "补测试", Kind: "ask", Asks: []prompts.SuperviseAsk{{ID: "ix1", Kind: proto.IxQuestion, Machine: "Mac", Session: "b2c3d4e5", Text: "用哪个分支？"}}},
		})})
	var want []string
	for _, line := range strings.Split(string(whole), "\n") {
		want = append(want, line)
		switch {
		case strings.HasPrefix(line, "（这是 Persona 的督办消息"):
			want = append(want, "这一轮通常从干净的上下文开始：之前几轮的对话不一定在你眼前，跨轮要记的都在任务台账里（简报、范围调整、已定的事、上次结论），需要时用 task_get 看。")
		case strings.HasPrefix(line, "<persona-supervision level="):
			want = append(want, prompts.SuperviseRoundMarker)
		case line == "   验收标准用 task_get 取原文" && strings.Contains(want[len(want)-2], "任务「修登录崩溃」"):
			want = append(want, "   上次结论（11-14 10:20）：rework，补深色截图")
		}
	}
	if w := strings.Join(want, "\n"); got != w {
		t.Fatalf("the round's message:\n%s\n--- want ---\n%s", got, w)
	}
}
