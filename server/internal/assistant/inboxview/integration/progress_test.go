package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	todoproj "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type stubTaskWorkspaceModule struct{}

func (stubTaskWorkspaceModule) Info() modapi.Info {
	return modapi.Info{
		ID:      "task-workspace",
		API:     modapi.API,
		Origin:  modapi.OriginBuiltin,
		Default: modapi.DefaultOn,
		Feature: "module.task-workspace",
	}
}

func (stubTaskWorkspaceModule) Register(modapi.Host) error { return nil }

func requestLang[T any](t *testing.T, s *assistant.Service, method, path, body, role, lang string, status int) T {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	req.Header.Set(assistant.RoleHeader, role)
	res := httptest.NewRecorder()
	s.ServeHTTP(res, req)
	if res.Code != status {
		t.Fatalf("%s %s (lang=%q) returned %d, want %d: %s", method, path, lang, res.Code, status, res.Body)
	}
	var out T
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return out
}

func TestFormatTaskStatusLineTrilingualAndPureCore(t *testing.T) {
	wsRow := db.TaskWorkspaceProgressRow{
		TaskID:          "t1",
		ProgressState:   string(w.TaskProgressWorking),
		ProgressSummary: "Running regression suite\nacross auth",
		ProgressOn:      "auth tests",
	}
	workingTask := w.TaskSummary{ID: "t1", Title: "Fix auth", Phase: w.CoreTaskPhaseWorking}
	for _, tc := range []struct {
		lang i18n.Lang
		want string
	}{
		{i18n.En, "Payments · Working · Running regression suite across auth"},
		{i18n.ZhHans, "Payments · 处理中 · Running regression suite across auth"},
		{i18n.Ja, "Payments · 作業中 · Running regression suite across auth"},
	} {
		if got := inboxview.FormatTaskStatusLine(tc.lang, workingTask, wsRow, "Payments"); got != tc.want {
			t.Errorf("workspace working (%s): got %q, want %q", tc.lang, got, tc.want)
		}
	}

	// ProgressOn fallback when ProgressSummary is empty.
	onOnly := db.TaskWorkspaceProgressRow{ProgressState: string(w.TaskProgressStuck), ProgressOn: "CI runner"}
	if got := inboxview.FormatTaskStatusLine(i18n.En, workingTask, onOnly, ""); got != "Stuck · CI runner" {
		t.Fatalf("progress_on fallback: got %q", got)
	}
	// Waiting-on-you and done-for-review workspace states.
	if got := inboxview.FormatTaskStatusLine(i18n.ZhHans, workingTask, db.TaskWorkspaceProgressRow{ProgressState: string(w.TaskProgressWaitingOnYou)}, ""); got != "等你确认" {
		t.Fatalf("waiting_on_you zh-Hans: got %q", got)
	}
	if got := inboxview.FormatTaskStatusLine(i18n.Ja, workingTask, db.TaskWorkspaceProgressRow{ProgressState: string(w.TaskProgressDoneForReview)}, ""); got != "確認待ち" {
		t.Fatalf("done_for_review ja: got %q", got)
	}

	// Terminal Core Task overrides stale open workspace progress.
	doneTask := w.TaskSummary{ID: "t1", Phase: w.CoreTaskPhaseDone}
	if got := inboxview.FormatTaskStatusLine(i18n.En, doneTask, wsRow, "Payments"); got != "Done" {
		t.Fatalf("terminal done should ignore stale workspace row, got %q", got)
	}
	cancelTask := w.TaskSummary{ID: "t1", Phase: w.CoreTaskPhaseCancelled}
	if got := inboxview.FormatTaskStatusLine(i18n.ZhHans, cancelTask, wsRow, "Payments"); got != "已取消" {
		t.Fatalf("terminal cancelled zh-Hans: got %q", got)
	}

	// Pure Core fallback across all phases, idle reasons, and wait kinds.
	pureCoreCases := []struct {
		name string
		lang i18n.Lang
		task w.TaskSummary
		want string
	}{
		{"idle bare en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle}, "Idle"},
		{"idle not_started en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonNotStarted}}, "Not started"},
		{"idle queued zh", i18n.ZhHans, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonQueued}}, "排队中"},
		{"idle start_failed ja", i18n.Ja, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonStartFailed}}, "開始できませんでした"},
		{"idle finished en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonFinished}}, "Agent finished"},
		{"idle stopped en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonStopped}}, "Stopped"},
		{"idle offline en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonComputerOffline}}, "Computer offline"},
		{"working en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWorking}, "Working"},
		{"pending_review en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhasePendingReview}, "Ready for review"},
		{"needs_you reason en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseNeedsYou, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindUser, Reason: "Confirm rollout"}}, "Needs you · Confirm rollout"},
		{"wait external en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "CI checks"}}, "Waiting externally · CI checks"},
		{"wait dep zh", i18n.ZhHans, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDependency}}, "等待前置任务"},
		{"wait date ja", i18n.Ja, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDate}}, "予定時刻待ち"},
		{"wait agent en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindAgent}}, "Waiting on Agent"},
		{"wait usage_limit en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindUsageLimit}}, "Paused by usage limit"},
		{"wait parked en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindParked}}, "Paused"},
		{"wait bare en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting}, "Waiting"},
	}
	for _, tc := range pureCoreCases {
		if got := inboxview.FormatTaskStatusLine(tc.lang, tc.task, db.TaskWorkspaceProgressRow{}, ""); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The write receipt must read like the Tasks list row the owner sees: the phase word plus the reason, not the wait-kind
// label the inbox brief line uses (#27785, N18).
func TestFormatTaskReceiptStatusMatchesTasksRow(t *testing.T) {
	cases := []struct {
		name string
		lang i18n.Lang
		task w.TaskSummary
		want string
	}{
		{"waiting external with reason en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "the deploy"}}, "Waiting · the deploy"},
		{"waiting external with reason zh", i18n.ZhHans, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "等测试 hub 部署完成"}}, "等待中 · 等测试 hub 部署完成"},
		{"waiting external with reason ja", i18n.Ja, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "デプロイ"}}, "待機中 · デプロイ"},
		{"waiting blocked by one title en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDependency, BlockedBy: []w.CoreTaskPrerequisite{{Title: "Organize the test data"}}}}, "Waiting · Blocked by Organize the test data"},
		{"waiting blocked by more en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDependency, BlockedBy: []w.CoreTaskPrerequisite{{Title: "Organize the test data"}, {Title: "Run checks"}}}}, "Waiting · Blocked by Organize the test data and 1 more"},
		{"waiting blocked by zh", i18n.ZhHans, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDependency, BlockedBy: []w.CoreTaskPrerequisite{{Title: "整理测试数据"}}}}, "等待中 · 被「整理测试数据」挡住"},
		{"waiting blocked by ja", i18n.Ja, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindDependency, BlockedBy: []w.CoreTaskPrerequisite{{Title: "テストデータを整理"}}}}, "待機中 · 「テストデータを整理」にブロックされています"},
		{"waiting external without reason en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting, Wait: &w.CoreTaskWait{Kind: w.TaskWaitKindExternal}}, "Waiting · Waiting externally"},
		{"waiting bare en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseWaiting}, "Waiting"},
		{"idle not started en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonNotStarted}}, "Not started"},
		{"done en", i18n.En, w.TaskSummary{Phase: w.CoreTaskPhaseDone}, "Done"},
	}
	for _, tc := range cases {
		if got := inboxview.FormatTaskReceiptStatus(tc.lang, tc.task); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOwnerDirectoryResolutionPriority(t *testing.T) {
	dir := inboxview.NewOwnerDirectory([]inboxview.DirectionRef{
		inboxview.NewDirectionRef("dir-pay", "Payments", "mac-pay", "dir-pay", false, false),
		inboxview.NewDirectionRef("dir-sup", "Core", "", "dir-sup", false, false),
		inboxview.NewDirectionRef("dir-out", "External", "mac-ext", "dir-out", true, false),
		inboxview.NewDirectionRef("dir-end", "Archived", "mac-end", "dir-end", false, true),
	}, "Persona", "mac-main", "main-sess")

	// 1. DirectionID wins over Supervisor and Origin.
	name, mid, sid := dir.Resolve(inboxview.NewTaskOwnerHints("dir-pay", "dir-sup", "main-sess", "mac-ag", "sess-ag"),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-lane", LaneSessionID: "sess-lane"})
	if name != "Payments" || mid != "mac-pay" || sid != "dir-pay" {
		t.Fatalf("priority 1 (DirectionID): got (%q, %q, %q)", name, mid, sid)
	}

	// 2. Outside / ended directions are skipped; Supervisor wins next (inheriting mainMachineID when dir.machineID is empty).
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("dir-out", "dir-sup", "dir-end", "mac-ag", "sess-ag"),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-lane", LaneSessionID: "sess-lane"})
	if name != "Core" || mid != "mac-main" || sid != "dir-sup" {
		t.Fatalf("priority 2 (Supervisor): got (%q, %q, %q)", name, mid, sid)
	}

	// 3. Origin matches active non-outside direction when DirectionID and Supervisor miss.
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("dir-end", "unknown", "dir-pay", "", ""), db.TaskWorkspaceProgressRow{})
	if name != "Payments" || mid != "mac-pay" || sid != "dir-pay" {
		t.Fatalf("priority 3 (Origin): got (%q, %q, %q)", name, mid, sid)
	}

	// 4. Fallback to task_workspace_tasks.(lane_machine_id, lane_session_id).
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("dir-out", "", "main-sess", "mac-ag", "sess-ag"),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-lane", LaneSessionID: "sess-lane"})
	if name != "" || mid != "mac-lane" || sid != "sess-lane" {
		t.Fatalf("priority 4 (workspace lane): got (%q, %q, %q)", name, mid, sid)
	}

	// 5. Fallback to active non-failed task agent.
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "mac-ag", "sess-ag"), db.TaskWorkspaceProgressRow{})
	if name != "" || mid != "mac-ag" || sid != "sess-ag" {
		t.Fatalf("priority 5 (active agent): got (%q, %q, %q)", name, mid, sid)
	}

	// 6. Final fallback to cfg.Main.
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""), db.TaskWorkspaceProgressRow{})
	if name != "Persona" || mid != "mac-main" || sid != "main-sess" {
		t.Fatalf("priority 6 (main): got (%q, %q, %q)", name, mid, sid)
	}

	// 7. Non-Main leader inherits defaultMachineID (cfg.MachineID) before mainMachineID.
	dirDefault := dir.WithDefaultMachine("mac-default")
	name, mid, sid = dirDefault.Resolve(inboxview.NewTaskOwnerHints("dir-sup", "", "", "", ""), db.TaskWorkspaceProgressRow{})
	if name != "Core" || mid != "mac-default" || sid != "dir-sup" {
		t.Fatalf("non-main default machine fallback: got (%q, %q, %q)", name, mid, sid)
	}

	// 8. Half-pair guard: workspace lane missing machine or session is skipped; direction with no machine clears routing pair.
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""),
		db.TaskWorkspaceProgressRow{LaneSessionID: "sess-only"})
	if mid != "mac-main" || sid != "main-sess" {
		t.Fatalf("lane missing machine should be skipped to main, got (%q, %q, %q)", name, mid, sid)
	}
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-only"})
	if mid != "mac-main" || sid != "main-sess" {
		t.Fatalf("lane missing session should be skipped to main, got (%q, %q, %q)", name, mid, sid)
	}
	noMachineDir := inboxview.NewOwnerDirectory([]inboxview.DirectionRef{
		inboxview.NewDirectionRef("dir-nomac", "NoMac", "", "dir-nomac", false, false),
	}, "Persona", "", "main-sess")
	name, mid, sid = noMachineDir.Resolve(inboxview.NewTaskOwnerHints("dir-nomac", "", "", "", ""), db.TaskWorkspaceProgressRow{})
	if name != "NoMac" || mid != "" || sid != "" {
		t.Fatalf("direction with no machine must clear both routing IDs, got (%q, %q, %q)", name, mid, sid)
	}
	name, mid, sid = noMachineDir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""), db.TaskWorkspaceProgressRow{})
	if mid != "" || sid != "" {
		t.Fatalf("main with no machine must not emit half-pair, got (%q, %q, %q)", name, mid, sid)
	}

	// 9. Outside, ended, archived, and machine-scoped deleted sessions are rejected in workspace lane & agent fallbacks.
	filtered := dir.WithInactive("archived-lane").WithInactivePair("mac-del", "deleted-lane")
	for _, lane := range []db.TaskWorkspaceProgressRow{
		{LaneMachineID: "mac-ext", LaneSessionID: "dir-out"},
		{LaneMachineID: "mac-end", LaneSessionID: "dir-end"},
		{LaneMachineID: "mac-any", LaneSessionID: "archived-lane"},
		{LaneMachineID: "mac-del", LaneSessionID: "deleted-lane"},
	} {
		name, mid, sid = filtered.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""), lane)
		if sid == wireids.SessionID(lane.LaneSessionID) || mid != "mac-main" || sid != "main-sess" {
			t.Fatalf("inactive lane %+v must be skipped to main, got (%q, %q, %q)", lane, name, mid, sid)
		}
	}
	// Same session ID on a different machine is NOT evicted by a machine-scoped deletion.
	name, mid, sid = filtered.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-alive", LaneSessionID: "deleted-lane"})
	if mid != "mac-alive" || sid != "deleted-lane" {
		t.Fatalf("live machine lane should remain routable, got (%q, %q, %q)", name, mid, sid)
	}
	// Workspace lane matching mainSessionID inherits mainName.
	name, mid, sid = dir.Resolve(inboxview.NewTaskOwnerHints("", "", "", "", ""),
		db.TaskWorkspaceProgressRow{LaneMachineID: "mac-main", LaneSessionID: "main-sess"})
	if name != "Persona" || mid != "mac-main" || sid != "main-sess" {
		t.Fatalf("main lane should inherit mainName, got (%q, %q, %q)", name, mid, sid)
	}
	// Inactive active-agent session is skipped cleanly.
	name, mid, sid = filtered.Resolve(inboxview.NewTaskOwnerHints("", "", "", "mac-any", "archived-lane"), db.TaskWorkspaceProgressRow{})
	if mid != "mac-main" || sid != "main-sess" {
		t.Fatalf("archived active-agent session must be skipped, got (%q, %q, %q)", name, mid, sid)
	}
}

func TestInboxProgressProjectionBatchAndLanguageDelta(t *testing.T) {
	st := openStore(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	progAt := now.Add(-2 * time.Minute)

	// Configure main conversation and one non-outside leader direction.
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"main":       "main-conv",
		"machine_id": "mac-hub",
		"leaders":    []string{"leader-pay"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.directions", map[string]any{
		"leader-pay": map[string]any{
			"machine_id": "mac-pay",
			"name":       "Payments",
			"by":         "user",
			"at":         now.Add(-time.Hour),
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Create two open tasks: one owned by leader-pay (with workspace progress), one suggested with lane fallback.
	for _, row := range []db.TodoRow{
		{ID: "t-confirmed", Title: "Fix checkout", CreatedAt: now, UpdatedAt: now, ItemType: db.ItemTypeTask, DirectionID: "leader-pay"},
		{ID: "t-suggested", Title: "Audit webhooks", CreatedAt: now, UpdatedAt: now, ItemType: db.ItemTypeTask},
	} {
		if err := st.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	// Seed task_workspace_tasks rolling progress via direct SQL-backed store method.
	if err := st.WriteProgress(ctx, db.ProgressWrite{
		TaskID: "t-confirmed",
		Progress: &db.TaskProgressRow{
			Summary: "Replaying payment retry tests",
			State:   string(w.TaskProgressWorking),
			On:      "PR #42",
			RunID:   "run-1",
			At:      progAt,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteProgress(ctx, db.ProgressWrite{
		TaskID: "t-suggested",
		Progress: &db.TaskProgressRow{
			Summary: "Waiting for webhook replay approval",
			State:   string(w.TaskProgressWaitingOnYou),
			On:      "deploy",
			RunID:   "run-2",
			At:      progAt,
		},
	}); err != nil {
		t.Fatal(err)
	}

	item1 := newItem("inbox-1", now)
	item1.Agent = &assistant.InboxAgent{TodoID: "t-confirmed"}
	item2 := newItem("inbox-2", now.Add(-time.Second))
	seedItems(t, st, item1, item2)
	if _, err := st.TaskLinks().CreateLink(ctx, db.TaskLinkRow{
		ID: "link-sugg-2", TaskID: "t-suggested", Kind: "inbox_item", ExternalRef: "inbox:inbox-2",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"inbox-2"}`)},
		State:              db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	type page struct {
		Cursor string                `json:"cursor"`
		Delta  bool                  `json:"delta"`
		Items  []assistant.InboxItem `json:"items"`
	}

	// 1. Pure Core mode (task-workspace module NOT loaded): 0 progress DB queries, graceful degradation.
	coreSvc := newService(st)
	st.progressReads = 0
	coreList := requestLang[page](t, coreSvc, "GET", "/api/v1/inbox?since=0", "", "", "en", 200)
	if st.progressReads != 0 {
		t.Fatalf("Pure Core must issue 0 task_workspace_tasks queries, got %d", st.progressReads)
	}
	byID := map[string]assistant.InboxItem{}
	for _, it := range coreList.Items {
		byID[it.ID] = it
	}
	if got := byID["inbox-1"].LinkedTasks; len(got) != 1 || got[0].ProgressState != "" || got[0].LeaderName != "Payments" ||
		got[0].LeaderMachineID != wireids.MachineID("mac-pay") || got[0].LeaderSessionID != wireids.SessionID("leader-pay") ||
		got[0].StatusLine != "Payments · Not started" {
		t.Fatalf("Pure Core inbox-1 projection: %+v", got)
	}

	// 2. Task Workspace ON: exactly 1 batched query across both items (0 N+1), populates all 8 fields.
	wsSvc := assistant.New(assistant.Options{
		Hub:     testHub{},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{stubTaskWorkspaceModule{}},
	})
	st.progressReads = 0
	enPage := requestLang[page](t, wsSvc, "GET", "/api/v1/inbox?since=0", "", "", "en", 200)
	if st.progressReads != 1 {
		t.Fatalf("Task Workspace ON must issue exactly 1 batch progress query, got %d", st.progressReads)
	}
	if enPage.Delta || enPage.Cursor == "" {
		t.Fatalf("initial since=0 page: delta=%v cursor=%q", enPage.Delta, enPage.Cursor)
	}
	byID = map[string]assistant.InboxItem{}
	for _, it := range enPage.Items {
		byID[it.ID] = it
	}
	cTask := byID["inbox-1"].LinkedTasks[0]
	if cTask.ProgressState != w.TaskProgressWorking || cTask.ProgressSummary != "Replaying payment retry tests" ||
		cTask.ProgressOn != "PR #42" || !cTask.ProgressAt.Equal(progAt) ||
		cTask.LeaderName != "Payments" || cTask.LeaderMachineID != "mac-pay" || cTask.LeaderSessionID != "leader-pay" ||
		cTask.StatusLine != "Payments · Working · Replaying payment retry tests" || cTask.LinkState != w.TaskLinkStateConfirmed {
		t.Fatalf("confirmed task workspace projection: %+v", cTask)
	}
	sTask := byID["inbox-2"].LinkedTasks[0]
	if sTask.LinkState != w.TaskLinkStateSuggested || sTask.ProgressState != w.TaskProgressWaitingOnYou ||
		sTask.LeaderName != "Persona" || sTask.LeaderMachineID != "mac-hub" || sTask.LeaderSessionID != "main-conv" ||
		sTask.StatusLine != "Persona · Waiting on you · Waiting for webhook replay approval" {
		t.Fatalf("suggested task workspace projection: %+v", sTask)
	}

	// 3. Language-aware delta cache: switching Accept-Language with the previous cursor must NOT reuse English snapshot.
	zhPage := requestLang[page](t, wsSvc, "GET", "/api/v1/inbox?since="+enPage.Cursor, "", "", "zh-Hans", 200)
	if zhPage.Delta || len(zhPage.Items) != 2 {
		t.Fatalf("language switch en->zh-Hans must return full snapshot, got delta=%v items=%d", zhPage.Delta, len(zhPage.Items))
	}
	zhByID := map[string]assistant.InboxItem{}
	for _, it := range zhPage.Items {
		zhByID[it.ID] = it
	}
	if got := zhByID["inbox-1"].LinkedTasks[0].StatusLine; got != "Payments · 处理中 · Replaying payment retry tests" {
		t.Fatalf("zh-Hans status_line: got %q", got)
	}
	jaPage := requestLang[page](t, wsSvc, "GET", "/api/v1/inbox?since="+zhPage.Cursor, "", "", "ja", 200)
	if jaPage.Delta || len(jaPage.Items) != 2 {
		t.Fatalf("language switch zh-Hans->ja must return full snapshot, got delta=%v items=%d", jaPage.Delta, len(jaPage.Items))
	}
	jaByID := map[string]assistant.InboxItem{}
	for _, it := range jaPage.Items {
		jaByID[it.ID] = it
	}
	if got := jaByID["inbox-1"].LinkedTasks[0].StatusLine; got != "Payments · 作業中 · Replaying payment retry tests" {
		t.Fatalf("ja status_line: got %q", got)
	}
	// Repeating the same language with the new cursor hits the delta cache cleanly.
	jaSame := requestLang[page](t, wsSvc, "GET", "/api/v1/inbox?since="+jaPage.Cursor, "", "", "ja", 200)
	if !jaSame.Delta || len(jaSame.Items) != 0 {
		t.Fatalf("same-language delta hit expected delta=true items=0, got delta=%v items=%d", jaSame.Delta, len(jaSame.Items))
	}

	// 4. Role guard: non-owner ("extension") role must receive zero projections.
	extDetail := requestLang[assistant.InboxItem](t, wsSvc, "GET", "/api/v1/inbox/inbox-1", "", "extension", "en", 200)
	if len(extDetail.LinkedTasks) != 0 {
		t.Fatalf("extension role must not receive task projections: %+v", extDetail.LinkedTasks)
	}

	// 5. Fail-open when ListTaskWorkspaceProgress returns an error: degrades cleanly to Core Task StatusLine.
	st.progressErr = errors.New("temporary db hiccup")
	defer func() { st.progressErr = nil }()
	degraded := requestLang[assistant.InboxItem](t, wsSvc, "GET", "/api/v1/inbox/inbox-1", "", "", "en", 200)
	if len(degraded.LinkedTasks) != 1 || degraded.LinkedTasks[0].ProgressState != "" || degraded.LinkedTasks[0].StatusLine != "Payments · Not started" {
		t.Fatalf("fail-open degradation mismatch: %+v", degraded.LinkedTasks)
	}
}

func TestInboxOwnerDirectoryFiltersArchivedAndDeletedLeaders(t *testing.T) {
	st := openStore(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"main":            "main-conv",
		"machine_id":      "mac-default",
		"main_machine_id": "mac-main",
		"leaders":         []string{"leader-archived", "leader-deleted", "leader-active"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.directions", map[string]any{
		"leader-archived": map[string]any{"machine_id": "mac-arc", "name": "Archived Team", "by": "user", "at": now.Add(-time.Hour)},
		"leader-deleted":  map[string]any{"machine_id": "mac-del", "name": "Deleted Team", "by": "user", "at": now.Add(-time.Hour)},
		"leader-active":   map[string]any{"name": "Active Team", "by": "user", "at": now.Add(-time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.archived", map[string]any{
		"leader-archived": map[string]any{"at": now.Add(-10 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.deleted_conversations", map[string]any{
		"mac-del:leader-deleted": map[string]any{"session_id": "leader-deleted", "machine_id": "mac-del", "at": now.Add(-10 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}

	for _, row := range []db.TodoRow{
		{ID: "t-arc", Title: "Task under archived", CreatedAt: now, UpdatedAt: now, ItemType: db.ItemTypeTask, DirectionID: "leader-archived"},
		{ID: "t-del", Title: "Task under deleted", CreatedAt: now, UpdatedAt: now, ItemType: db.ItemTypeTask, DirectionID: "leader-deleted"},
		{ID: "t-act", Title: "Task under active", CreatedAt: now, UpdatedAt: now, ItemType: db.ItemTypeTask, DirectionID: "leader-active"},
	} {
		if err := st.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	itArc := newItem("inbox-arc", now)
	itArc.Agent = &assistant.InboxAgent{TodoID: "t-arc"}
	itDel := newItem("inbox-del", now.Add(-time.Second))
	itDel.Agent = &assistant.InboxAgent{TodoID: "t-del"}
	itAct := newItem("inbox-act", now.Add(-2*time.Second))
	itAct.Agent = &assistant.InboxAgent{TodoID: "t-act"}
	seedItems(t, st, itArc, itDel, itAct)

	svc := newService(st)
	gotArc := requestLang[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/inbox-arc", "", "", "en", 200)
	if len(gotArc.LinkedTasks) != 1 || gotArc.LinkedTasks[0].LeaderSessionID == "leader-archived" ||
		gotArc.LinkedTasks[0].LeaderMachineID != "mac-main" || gotArc.LinkedTasks[0].LeaderSessionID != "main-conv" {
		t.Fatalf("archived leader must be skipped to main: %+v", gotArc.LinkedTasks)
	}
	gotDel := requestLang[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/inbox-del", "", "", "en", 200)
	if len(gotDel.LinkedTasks) != 1 || gotDel.LinkedTasks[0].LeaderSessionID == "leader-deleted" ||
		gotDel.LinkedTasks[0].LeaderMachineID != "mac-main" || gotDel.LinkedTasks[0].LeaderSessionID != "main-conv" {
		t.Fatalf("deleted leader must be skipped to main: %+v", gotDel.LinkedTasks)
	}
	gotAct := requestLang[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/inbox-act", "", "", "en", 200)
	if len(gotAct.LinkedTasks) != 1 || gotAct.LinkedTasks[0].LeaderName != "Active Team" ||
		gotAct.LinkedTasks[0].LeaderMachineID != "mac-default" || gotAct.LinkedTasks[0].LeaderSessionID != "leader-active" {
		t.Fatalf("active non-main leader without machine_id must fall back to cfg.MachineID: %+v", gotAct.LinkedTasks)
	}
}

func TestStaleWorkspaceProgressSuppressedByNewerCoreTaskProgress(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	staleAt := base.Add(-9 * time.Hour)
	newerAt := base.Add(-1 * time.Hour)
	olderAt := base.Add(-12 * time.Hour)

	staleWS := db.TaskWorkspaceProgressRow{
		TaskID:          "t-stale",
		ProgressState:   string(w.TaskProgressStuck),
		ProgressSummary: "Old deploy failure",
		ProgressOn:      "staging",
		ProgressAt:      staleAt,
		LaneMachineID:   "mac-lane",
		LaneSessionID:   "sess-lane",
	}
	baseTask := w.TaskSummary{
		ID:    "t-stale",
		Title: "Fix deployment",
		Phase: w.CoreTaskPhaseWorking,
	}
	owners := inboxview.NewOwnerDirectory(nil, "Persona", "mac-main", "main-sess")

	cases := []struct {
		name       string
		facts      todoproj.Facts
		view       w.TodoSummary
		wait       *w.TodoWait
		task       w.TaskSummary
		wantStatus string
	}{
		{
			name:       "runtime_at",
			facts:      todoproj.Facts{ID: "t-stale", RuntimeAt: newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "supervision_updated_at",
			facts:      todoproj.Facts{ID: "t-stale", Supervision: &todoproj.Supervision{UpdatedAt: newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "supervision_pending_since",
			facts:      todoproj.Facts{ID: "t-stale", Supervision: &todoproj.Supervision{PendingSince: &newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "supervision_followed_up_at",
			facts:      todoproj.Facts{ID: "t-stale", Supervision: &todoproj.Supervision{FollowedUpAt: &newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "supervision_progress_at",
			facts:      todoproj.Facts{ID: "t-stale", Supervision: &todoproj.Supervision{Progress: &todoproj.Progress{At: newerAt}}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "supervision_latest_review_at",
			facts: todoproj.Facts{
				ID: "t-stale",
				Supervision: &todoproj.Supervision{
					Reviews: []todoproj.Review{{At: olderAt, Verdict: "parked"}, {At: newerAt, Verdict: "rework"}},
				},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "supervision_earlier_review_at",
			facts: todoproj.Facts{
				ID: "t-stale",
				Supervision: &todoproj.Supervision{
					Reviews: []todoproj.Review{{At: newerAt, Verdict: "rework"}, {At: olderAt, Verdict: "parked"}},
				},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "supervision_parked_review_at",
			facts: todoproj.Facts{
				ID: "t-stale",
				Supervision: &todoproj.Supervision{
					State:   "parked",
					Parked:  &todoproj.Parked{Reason: "Upstream release"},
					Reviews: []todoproj.Review{{At: newerAt, Verdict: "parked"}},
				},
			},
			task: w.TaskSummary{
				ID:    "t-stale",
				Title: "Fix deployment",
				Phase: w.CoreTaskPhaseWaiting,
				Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "Upstream release"},
			},
			wantStatus: "Waiting externally · Upstream release",
		},
		{
			name:       "view_since",
			facts:      todoproj.Facts{ID: "t-stale"},
			view:       w.TodoSummary{Since: newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:  "wait_since",
			facts: todoproj.Facts{ID: "t-stale"},
			wait:  &w.TodoWait{Kind: w.TodoWaitKindExternalEvent, Reason: "CI build", Since: newerAt},
			task: w.TaskSummary{
				ID:    "t-stale",
				Title: "Fix deployment",
				Phase: w.CoreTaskPhaseWaiting,
				Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "CI build"},
			},
			wantStatus: "Waiting externally · CI build",
		},
		{
			name: "active_session_updated_at",
			facts: todoproj.Facts{
				ID:       "t-stale",
				Agents:   []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run"}},
				Sessions: []proto.Session{{MachineID: "mac-run", SessionID: "sess-run", UpdatedAt: newerAt}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "active_session_activity_at",
			facts: todoproj.Facts{
				ID:       "t-stale",
				Agents:   []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run"}},
				Sessions: []proto.Session{{MachineID: "mac-run", SessionID: "sess-run", ActivityAt: &newerAt}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "active_session_work_turn_at",
			facts: todoproj.Facts{
				ID:     "t-stale",
				Agents: []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run"}},
				Sessions: []proto.Session{{
					MachineID: "mac-run",
					SessionID: "sess-run",
					Work:      &proto.WorkState{TurnAt: newerAt},
				}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "agent_linked_at",
			facts: todoproj.Facts{
				ID:     "t-stale",
				Agents: []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run", LinkedAt: &newerAt}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "agent_released_at",
			facts: todoproj.Facts{
				ID:     "t-stale",
				Agents: []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run", ReleasedAt: &newerAt}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name: "agent_dismissed_at",
			facts: todoproj.Facts{
				ID:     "t-stale",
				Agents: []todoproj.Agent{{MachineID: "mac-run", SessionID: "sess-run", DismissedAt: &newerAt}},
			},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "ask_asked_at",
			facts:      todoproj.Facts{ID: "t-stale", Ask: &todoproj.Ask{AskedAt: newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "start_wait_since",
			facts:      todoproj.Facts{ID: "t-stale", StartWait: &w.TodoWait{Kind: w.TodoWaitKindExternalEvent, Since: newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "start_queued_at",
			facts:      todoproj.Facts{ID: "t-stale", StartQueuedAt: newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "orphan_since",
			facts:      todoproj.Facts{ID: "t-stale", OrphanSince: newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "reopened_at",
			facts:      todoproj.Facts{ID: "t-stale", ReopenedAt: &newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "restored_at",
			facts:      todoproj.Facts{ID: "t-stale", RestoredAt: &newerAt},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "delivery_at",
			facts:      todoproj.Facts{ID: "t-stale", Delivery: &todoproj.Delivery{State: "merged", At: newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:       "external_run_updated_at",
			facts:      todoproj.Facts{ID: "t-stale", ExternalRun: &w.TodoExternalRun{UpdatedAt: newerAt}},
			task:       baseTask,
			wantStatus: "Working",
		},
		{
			name:  "task_idle_since",
			facts: todoproj.Facts{ID: "t-stale"},
			task: w.TaskSummary{
				ID:    "t-stale",
				Title: "Fix deployment",
				Phase: w.CoreTaskPhaseIdle,
				Idle:  &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonStopped, Since: newerAt},
			},
			wantStatus: "Stopped",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inboxview.CoreTaskProgressAt(&tc.facts, tc.view, tc.wait, tc.task); !got.Equal(newerAt) {
				t.Fatalf("CoreTaskProgressAt() = %v, want %v", got, newerAt)
			}
			hints := map[string]inboxview.TaskOwnerHints{
				"t-stale": inboxview.TaskHintsFromFacts("", "", "", &tc.facts, tc.view, tc.wait, tc.task),
			}
			projected, err := inboxview.Project(
				t.Context(),
				i18n.En,
				[]string{"ib-1"},
				nil,
				func(context.Context, []string) ([]db.InboxTodoLink, error) {
					return []db.InboxTodoLink{{
						InboxItem: "ib-1", Todo: "t-stale", LinkID: "l-1",
						State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual,
					}}, nil
				},
				nil,
				func(context.Context, map[string]bool, map[string]bool) (inboxview.TaskBatch, error) {
					return inboxview.NewTaskBatch(map[string]w.TaskSummary{"t-stale": tc.task}, nil).
						WithProgress(map[string]db.TaskWorkspaceProgressRow{"t-stale": staleWS}, hints, owners), nil
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			linked := projected["ib-1"].LinkedTasks
			if len(linked) != 1 {
				t.Fatalf("expected 1 linked task, got %+v", linked)
			}
			got := linked[0]
			if got.StatusLine != tc.wantStatus {
				t.Fatalf("StatusLine = %q, want %q", got.StatusLine, tc.wantStatus)
			}
			if got.ProgressState != "" || got.ProgressSummary != "" || got.ProgressOn != "" || !got.ProgressAt.IsZero() {
				t.Fatalf("stale workspace progress must be cleared, got state=%q summary=%q on=%q at=%v",
					got.ProgressState, got.ProgressSummary, got.ProgressOn, got.ProgressAt)
			}
			if got.LeaderMachineID != "mac-lane" || got.LeaderSessionID != "sess-lane" {
				t.Fatalf("raw workspace lane routing must be preserved, got (%q, %q)", got.LeaderMachineID, got.LeaderSessionID)
			}
		})
	}

	// Direct FormatTaskStatusLine check: task.Idle.Since newer than ws.ProgressAt suppresses stale workspace progress.
	idleNewer := w.TaskSummary{
		ID:    "t-stale",
		Phase: w.CoreTaskPhaseIdle,
		Idle:  &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonStopped, Since: newerAt},
	}
	if got := inboxview.FormatTaskStatusLine(i18n.En, idleNewer, staleWS, "Payments"); got != "Payments · Stopped" {
		t.Fatalf("FormatTaskStatusLine with newer Idle.Since = %q, want %q", got, "Payments · Stopped")
	}

	// EffectiveWorkspaceProgress preserves LaneMachineID/LaneSessionID even when clearing terminal or stale progress.
	eff := inboxview.EffectiveWorkspaceProgress(w.TaskSummary{ID: "t-stale", Phase: w.CoreTaskPhaseDone}, staleWS, time.Time{})
	if eff.ProgressState != "" || eff.ProgressSummary != "" || eff.ProgressOn != "" || !eff.ProgressAt.IsZero() ||
		eff.LaneMachineID != "mac-lane" || eff.LaneSessionID != "sess-lane" {
		t.Fatalf("EffectiveWorkspaceProgress terminal mismatch: %+v", eff)
	}
}

func TestFreshWorkspaceProgressMetadataPollingAndLedgerWait(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	olderAt := base.Add(-5 * time.Minute)
	laterAt := base.Add(1 * time.Hour)

	freshWS := db.TaskWorkspaceProgressRow{
		TaskID:          "t-1",
		ProgressState:   string(w.TaskProgressStuck),
		ProgressSummary: "Need database credentials",
		ProgressOn:      "migration",
		ProgressAt:      base,
		LaneMachineID:   "mac-lane",
		LaneSessionID:   "sess-lane",
	}
	owners := inboxview.NewOwnerDirectory(nil, "Persona", "mac-main", "main-sess")

	projectOne := func(t *testing.T, facts todoproj.Facts, view w.TodoSummary, wait *w.TodoWait, task w.TaskSummary, ws db.TaskWorkspaceProgressRow) w.InboxLinkedTask {
		t.Helper()
		hints := map[string]inboxview.TaskOwnerHints{
			"t-1": inboxview.TaskHintsFromFacts("", "", "", &facts, view, wait, task),
		}
		projected, err := inboxview.Project(
			t.Context(),
			i18n.En,
			[]string{"ib-1"},
			nil,
			func(context.Context, []string) ([]db.InboxTodoLink, error) {
				return []db.InboxTodoLink{{
					InboxItem: "ib-1", Todo: "t-1", LinkID: "l-1",
					State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual,
				}}, nil
			},
			nil,
			func(context.Context, map[string]bool, map[string]bool) (inboxview.TaskBatch, error) {
				return inboxview.NewTaskBatch(map[string]w.TaskSummary{"t-1": task}, nil).
					WithProgress(map[string]db.TaskWorkspaceProgressRow{"t-1": ws}, hints, owners), nil
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(projected["ib-1"].LinkedTasks) != 1 {
			t.Fatalf("expected 1 linked task, got %+v", projected["ib-1"].LinkedTasks)
		}
		return projected["ib-1"].LinkedTasks[0]
	}

	assertFreshPreserved := func(t *testing.T, got w.InboxLinkedTask, wantAt time.Time) {
		t.Helper()
		if got.ProgressState != w.TaskProgressStuck || got.ProgressSummary != "Need database credentials" ||
			got.ProgressOn != "migration" || !got.ProgressAt.Equal(wantAt) ||
			got.StatusLine != "Stuck · Need database credentials" {
			t.Fatalf("fresh stuck snapshot should be preserved, got %+v", got)
		}
		if got.LeaderMachineID != "mac-lane" || got.LeaderSessionID != "sess-lane" {
			t.Fatalf("lane routing mismatch: (%q, %q)", got.LeaderMachineID, got.LeaderSessionID)
		}
	}

	// 1. Fresh stuck snapshot (ProgressAt >= Core Task timestamps) is preserved.
	t.Run("fresh_newer_than_core", func(t *testing.T) {
		facts := todoproj.Facts{
			ID:        "t-1",
			RuntimeAt: olderAt,
			Supervision: &todoproj.Supervision{
				UpdatedAt: olderAt,
			},
		}
		task := w.TaskSummary{ID: "t-1", Phase: w.CoreTaskPhaseWorking}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{Since: olderAt}, nil, task, freshWS), base)
	})

	t.Run("fresh_equal_to_core", func(t *testing.T) {
		facts := todoproj.Facts{ID: "t-1", RuntimeAt: base}
		task := w.TaskSummary{ID: "t-1", Phase: w.CoreTaskPhaseWorking}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{Since: base}, nil, task, freshWS), base)
	})

	// 2. Harmless metadata edit (UpdatedAt > ProgressAt without real progress) must NOT suppress fresh stuck.
	t.Run("metadata_edit_does_not_suppress_fresh_stuck", func(t *testing.T) {
		facts := todoproj.Facts{
			ID:        "t-1",
			UpdatedAt: laterAt,
			RuntimeAt: olderAt,
		}
		task := w.TaskSummary{ID: "t-1", Phase: w.CoreTaskPhaseIdle, Idle: &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonNotStarted}}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, nil, task, freshWS), base)
	})

	// 3. Polling/read timestamps (PRStatus.CheckedAt, OtherPRs[].CheckedAt, SeenAt) and released/dismissed sessions
	// must NOT suppress fresh stuck.
	t.Run("polling_and_read_timestamps_excluded", func(t *testing.T) {
		releasedAt := olderAt
		dismissedAt := olderAt
		facts := todoproj.Facts{
			ID:        "t-1",
			UpdatedAt: laterAt,
			SeenAt:    &laterAt,
			PRStatus:  &todoproj.PRStatus{URL: "https://github.com/org/repo/pull/1", State: "open", CheckedAt: laterAt},
			OtherPRs:  []todoproj.PRStatus{{URL: "https://github.com/org/repo/pull/2", State: "open", CheckedAt: laterAt}},
			Agents: []todoproj.Agent{
				{MachineID: "mac-1", SessionID: "s-rel", ReleasedAt: &releasedAt},
				{MachineID: "mac-1", SessionID: "s-dis", DismissedAt: &dismissedAt},
			},
			Sessions: []proto.Session{
				{MachineID: "mac-1", SessionID: "s-rel", UpdatedAt: laterAt, StateSince: laterAt, ActivityAt: &laterAt},
				{MachineID: "mac-1", SessionID: "s-dis", UpdatedAt: laterAt, StateSince: laterAt, ActivityAt: &laterAt},
			},
		}
		// Even in waiting phase with zero wait.Since (PR wait), WaitingKind is empty so UpdatedAt is NOT used.
		task := w.TaskSummary{
			ID:    "t-1",
			Phase: w.CoreTaskPhaseWaiting,
			Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "PR #1"},
		}
		wait := &w.TodoWait{Kind: w.TodoWaitKindPrMerge}
		if got := inboxview.CoreTaskProgressAt(&facts, w.TodoSummary{}, wait, task); !got.Equal(olderAt) {
			t.Fatalf("polling/read/released session times must be ignored (only older ReleasedAt/DismissedAt remain), got %v want %v", got, olderAt)
		}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, wait, task, freshWS), base)
	})

	// 3b. Volatile session StateSince (Hub restart and SeenAt unread->idle transitions) must NOT suppress fresh stuck,
	// even when propagated into view.Since, wait.Since, or task.Idle.Since.
	t.Run("volatile_state_since_hub_restart_does_not_suppress_fresh_stuck", func(t *testing.T) {
		facts := todoproj.Facts{
			ID:     "t-1",
			Agents: []todoproj.Agent{{MachineID: "mac-1", SessionID: "s-run", LinkedAt: &olderAt}},
			Sessions: []proto.Session{{
				MachineID:  "mac-1",
				SessionID:  "s-run",
				UpdatedAt:  olderAt,
				ActivityAt: &olderAt,
				Work:       &proto.WorkState{TurnAt: olderAt},
				StateSince: laterAt,
			}},
		}
		view := w.TodoSummary{Since: laterAt}
		wait := &w.TodoWait{Kind: w.TodoWaitKindUsageLimit, Since: laterAt}
		task := w.TaskSummary{
			ID:    "t-1",
			Phase: w.CoreTaskPhaseIdle,
			Idle:  &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonFinished, Since: laterAt},
		}
		if got := inboxview.CoreTaskProgressAt(&facts, view, wait, task); !got.Equal(olderAt) {
			t.Fatalf("volatile StateSince leaked into CoreTaskProgressAt: got %v, want %v", got, olderAt)
		}
		assertFreshPreserved(t, projectOne(t, facts, view, wait, task, freshWS), base)
	})

	t.Run("volatile_state_since_seen_transition_and_zero_durable_excluded", func(t *testing.T) {
		facts := todoproj.Facts{
			ID:       "t-1",
			Agents:   []todoproj.Agent{{MachineID: "mac-1", SessionID: "s-seen"}},
			Sessions: []proto.Session{{MachineID: "mac-1", SessionID: "s-seen", StateSince: laterAt}},
		}
		view := w.TodoSummary{Since: laterAt}
		task := w.TaskSummary{
			ID:    "t-1",
			Phase: w.CoreTaskPhaseIdle,
			Idle:  &w.CoreTaskIdle{Reason: w.CoreTaskIdleReasonFinished, Since: laterAt},
		}
		if got := inboxview.CoreTaskProgressAt(&facts, view, nil, task); !got.IsZero() {
			t.Fatalf("volatile StateSince without durable timestamps must return zero, got %v", got)
		}
		assertFreshPreserved(t, projectOne(t, facts, view, nil, task, freshWS), base)
	})

	// 3c. Errored agent links and archived/deleted sessions must be ignored.
	t.Run("errored_archived_deleted_sessions_ignored", func(t *testing.T) {
		deletedSess := proto.Session{
			MachineID:  "mac-1",
			SessionID:  "s-del",
			UpdatedAt:  laterAt,
			ActivityAt: &laterAt,
			Work:       &proto.WorkState{TurnAt: laterAt},
		}
		deletedSess.SetDeleted(true)
		facts := todoproj.Facts{
			ID: "t-1",
			Agents: []todoproj.Agent{
				{MachineID: "mac-1", SessionID: "s-err", StartError: "launch failed", LinkedAt: &laterAt},
				{MachineID: "mac-1", SessionID: "s-arc", LinkedAt: &olderAt},
				{MachineID: "mac-1", SessionID: "s-del", LinkedAt: &olderAt},
			},
			Sessions: []proto.Session{
				{MachineID: "mac-1", SessionID: "s-err", UpdatedAt: laterAt, ActivityAt: &laterAt},
				{MachineID: "mac-1", SessionID: "s-arc", Archived: true, UpdatedAt: laterAt, ActivityAt: &laterAt, Work: &proto.WorkState{TurnAt: laterAt}},
				deletedSess,
			},
		}
		task := w.TaskSummary{ID: "t-1", Phase: w.CoreTaskPhaseWorking}
		if got := inboxview.CoreTaskProgressAt(&facts, w.TodoSummary{}, nil, task); !got.Equal(olderAt) {
			t.Fatalf("errored/archived/deleted sessions must be ignored, got %v want %v", got, olderAt)
		}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, nil, task, freshWS), base)
	})

	// 3d. Silent parked background polls bumping only sv.UpdatedAt must NOT suppress a fresher stuck snapshot.
	t.Run("parked_silent_poll_updated_at_excluded", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			sv   *todoproj.Supervision
			wait *w.TodoWait
		}{
			{
				name: "with_parked_review_at",
				sv: &todoproj.Supervision{
					State:     "parked",
					Parked:    &todoproj.Parked{Reason: "Waiting on CI watch"},
					Reviews:   []todoproj.Review{{Verdict: "parked", At: olderAt}},
					UpdatedAt: laterAt,
				},
			},
			{
				name: "with_durable_wait_since",
				sv: &todoproj.Supervision{
					State:     "parked",
					Parked:    &todoproj.Parked{Reason: "Waiting on reply"},
					UpdatedAt: laterAt,
				},
				wait: &w.TodoWait{Kind: w.TodoWaitKindPersonReply, Since: olderAt},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				facts := todoproj.Facts{ID: "t-1", Supervision: tc.sv}
				task := w.TaskSummary{
					ID:    "t-1",
					Phase: w.CoreTaskPhaseWaiting,
					Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "Waiting on CI watch"},
				}
				if got := inboxview.CoreTaskProgressAt(&facts, w.TodoSummary{}, tc.wait, task); !got.Equal(olderAt) {
					t.Fatalf("silent parked poll sv.UpdatedAt leaked: got %v, want %v", got, olderAt)
				}
				assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, tc.wait, task, freshWS), base)
			})
		}
	})

	// 3e. Tight ledgerWait check: owner_decision / owner_action and structured zero-Since waits
	// (PR merge, todo handoff, external blockers with WaitingOn/URL) must NOT trigger UpdatedAt fallback.
	t.Run("tight_ledger_wait_excludes_non_ledger_waits", func(t *testing.T) {
		task := w.TaskSummary{
			ID:    "t-1",
			Phase: w.CoreTaskPhaseWaiting,
			Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "Wait detail"},
		}
		for _, tc := range []struct {
			name        string
			waitingKind string
			wait        *w.TodoWait
		}{
			{"owner_decision_nil_wait", string(w.TodoJourneyWaitingOwnerDecision), nil},
			{"owner_action_nil_wait", string(w.TodoJourneyWaitingOwnerAction), nil},
			{"external_with_pr_merge_wait", string(w.TodoJourneyWaitingExternal), &w.TodoWait{Kind: w.TodoWaitKindPrMerge}},
			{"external_with_todo_handoff_wait", string(w.TodoJourneyWaitingExternal), &w.TodoWait{Kind: w.TodoWaitKindTodoHandoff, HandoffTodoID: "t-dep"}},
			{"external_with_blocker_waiting_on", string(w.TodoJourneyWaitingExternal), &w.TodoWait{Kind: w.TodoWaitKindExternalEvent, WaitingOn: "Upstream job"}},
			{"external_with_blocker_url", string(w.TodoJourneyWaitingExternal), &w.TodoWait{Kind: w.TodoWaitKindExternalEvent, URL: "https://example.com/pr/1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				facts := todoproj.Facts{ID: "t-1", UpdatedAt: laterAt, WaitingKind: tc.waitingKind}
				if got := inboxview.CoreTaskProgressAt(&facts, w.TodoSummary{}, tc.wait, task); !got.IsZero() {
					t.Fatalf("%s must not trigger ledgerWait fallback, got %v", tc.name, got)
				}
				assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, tc.wait, task, freshWS), base)
			})
		}
	})

	// 4. Narrow ledgerWait fallback: Phase == waiting, wait == nil or zero wait.Since, WaitingKind != "",
	// UpdatedAt > ws.ProgressAt -> suppresses stale stuck and shows Core Task waiting status.
	for _, tc := range []struct {
		name string
		wait *w.TodoWait
	}{
		{"nil_wait", nil},
		{"zero_wait_since", &w.TodoWait{Kind: w.TodoWaitKindExternalEvent, Reason: "QA sign-off"}},
	} {
		t.Run("ledger_wait_fallback_"+tc.name, func(t *testing.T) {
			facts := todoproj.Facts{
				ID:          "t-1",
				UpdatedAt:   laterAt,
				WaitingKind: string(w.TodoJourneyWaitingExternal),
				WaitingOn:   "QA sign-off",
			}
			task := w.TaskSummary{
				ID:    "t-1",
				Phase: w.CoreTaskPhaseWaiting,
				Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "QA sign-off"},
			}
			if got := inboxview.CoreTaskProgressAt(&facts, w.TodoSummary{}, tc.wait, task); !got.Equal(laterAt) {
				t.Fatalf("ledgerWait CoreTaskProgressAt() = %v, want %v", got, laterAt)
			}
			got := projectOne(t, facts, w.TodoSummary{}, tc.wait, task, freshWS)
			if got.StatusLine != "Waiting externally · QA sign-off" {
				t.Fatalf("StatusLine = %q, want %q", got.StatusLine, "Waiting externally · QA sign-off")
			}
			if got.ProgressState != "" || got.ProgressSummary != "" || got.ProgressOn != "" || !got.ProgressAt.IsZero() {
				t.Fatalf("stale stuck progress should be cleared for newer ledgerWait, got %+v", got)
			}
			if got.LeaderMachineID != "mac-lane" || got.LeaderSessionID != "sess-lane" {
				t.Fatalf("lane routing should remain intact, got (%q, %q)", got.LeaderMachineID, got.LeaderSessionID)
			}
		})
	}

	// 5. LedgerWait with a NEWER fresh workspace snapshot still preserves workspace progress.
	t.Run("ledger_wait_with_newer_workspace_progress", func(t *testing.T) {
		newerWS := freshWS
		newerWS.ProgressAt = laterAt.Add(10 * time.Minute)
		facts := todoproj.Facts{
			ID:          "t-1",
			UpdatedAt:   laterAt,
			WaitingKind: string(w.TodoJourneyWaitingExternal),
			WaitingOn:   "QA sign-off",
		}
		task := w.TaskSummary{
			ID:    "t-1",
			Phase: w.CoreTaskPhaseWaiting,
			Wait:  &w.CoreTaskWait{Kind: w.TaskWaitKindExternal, Reason: "QA sign-off"},
		}
		assertFreshPreserved(t, projectOne(t, facts, w.TodoSummary{}, nil, task, newerWS), newerWS.ProgressAt)
	})

	// 6. Zero ProgressAt remains backward compatible for non-terminal tasks.
	t.Run("zero_progress_at_compatible", func(t *testing.T) {
		zeroAtWS := freshWS
		zeroAtWS.ProgressAt = time.Time{}
		facts := todoproj.Facts{ID: "t-1", RuntimeAt: laterAt}
		task := w.TaskSummary{ID: "t-1", Phase: w.CoreTaskPhaseWorking}
		got := projectOne(t, facts, w.TodoSummary{Since: laterAt}, nil, task, zeroAtWS)
		if got.ProgressState != w.TaskProgressStuck || got.StatusLine != "Stuck · Need database credentials" || !got.ProgressAt.IsZero() {
			t.Fatalf("zero ProgressAt should remain compatible, got %+v", got)
		}
	})
}
