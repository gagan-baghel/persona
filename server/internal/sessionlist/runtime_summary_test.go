package sessionlist

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The tests in this file are the hub root's pure runtime-summary white-box tests, converged with the projection
// into this package (#34788 Lane H6). They lock the bounded JSON projection byte for byte.

func TestRuntimeSummaryBackgroundProgress(t *testing.T) {
	at := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	s := proto.Session{MachineID: "fixture-device", SessionID: "worker", State: "working", BackgroundWorking: true,
		Background: []proto.BackgroundTask{{ID: "command", Kind: "shell", Command: "private command"}, {ID: "monitor", Kind: "monitor"}, {ID: "flow", Kind: "workflow"}, {ID: "sub", Kind: "agent"}, {ID: "service", Kind: "shell", Daemon: true}},
		Subagents:  []proto.Subagent{{Running: true}},
		Workflows: []proto.Workflow{{TaskID: "ended", Status: "completed"}, {TaskID: "flow", Running: true, Status: "running", Name: strings.Repeat("n", 300), Phase: "Adversarial review", Phases: []string{"Review", "Adversarial review"}, PhaseIndex: 2,
			AgentsStarted: 6, AgentsDone: 5, AgentsRunning: 1, StartedAt: at, Agents: []proto.WorkflowAgent{{ID: "private-agent"}}, Error: "private error"}},
	}
	s.SetBackgroundEnded([]proto.BackgroundTask{{ID: "ended", Kind: "shell", Command: "private ended command"}})
	got := RuntimeSummary(s)
	if len(got.BackgroundEnded()) != 0 || len(s.BackgroundEnded()) != 1 || len(s.Background) != 5 || !s.Background[4].Daemon {
		t.Fatalf("summary retained outcomes or mutated details: got %+v source %+v", got.BackgroundEnded(), s.Background)
	}
	// The hub's agentStateOf derives its background count from the same BlockingBackground sequence.
	if got.BackgroundTasksCount != 2 || got.RunningSubagents != 1 || got.RunningWorkflows != 1 || got.BackgroundCount != 4 || s.BlockingBackgroundCount() != 4 || !got.Waiting {
		t.Fatalf("wrong independent counts: %+v", got)
	}
	flow := got.WorkflowProgress
	if flow == nil || flow.TaskID != "flow" || flow.Phase != "Adversarial review" || flow.AgentsDone != 5 || flow.AgentsStarted != 6 || flow.PhaseCount != 2 || len(flow.Name) != 256 {
		t.Fatalf("missing compact progress: %+v", flow)
	}
	b, err := json.Marshal(&got)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{`"background_tasks_count":2`, `"workflow_progress":`, `"agents_done":5`, `"phase":"Adversarial review"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s: %s", want, text)
		}
	}
	for _, private := range []string{"private command", "private ended command", "private-agent", "private error", `"agents":`, `"phases":`, `"background":`, `"background_ended":`, `"subagents":`, `"workflows":`} {
		if strings.Contains(text, private) {
			t.Fatalf("summary includes detail %s: %s", private, text)
		}
	}
	ended := RuntimeSummary(proto.Session{Background: s.Background[4:]}) // Only the service remains.
	b, _ = json.Marshal(ended)
	if ended.Waiting || ended.BackgroundCount != 0 || ended.BackgroundTasksCount != 0 ||
		ended.WorkflowProgress != nil || strings.Contains(string(b), `"workflow_progress"`) || !strings.Contains(string(b), `"background_tasks_count":0`) {
		t.Fatalf("finished work did not clear: %s", b)
	}
}

func TestRuntimeSummaryLegacyBackgroundKinds(t *testing.T) {
	got := RuntimeSummary(proto.Session{Background: []proto.BackgroundTask{{ID: "flow", Kind: "workflow"}, {ID: "sub", Kind: "agent"}, {ID: "shell", Kind: "shell"}}})
	if got.BackgroundTasksCount != 1 || got.RunningWorkflows != 1 || got.RunningSubagents != 1 || got.WorkflowProgress != nil {
		t.Fatalf("legacy work kinds lost: %+v", got)
	}
}

// An assistant conversation's model pick stays on its summary row: Android swaps its Persona chats for the list's rows
// whole, and Apple keeps only the fields it copies back (#5033).
func TestRuntimeSummaryKeepsTheModelPick(t *testing.T) {
	got := RuntimeSummary(proto.Session{SessionID: "chat", Assistant: true, ModelPick: &proto.ModelPick{Launcher: "cx", Model: "gpt-5"}})
	b, err := json.Marshal(&got)
	if err != nil || !strings.Contains(string(b), `"model_pick":{"launcher":"cx","model":"gpt-5"}`) {
		t.Fatalf("%s %v", b, err)
	}
}

func TestRuntimeSummaryKeepsEffortChange(t *testing.T) {
	row := RuntimeSummary(proto.Session{Effort: "low", PendingEffort: new("high"), EffortChangeFailed: true})
	if row.Effort != "low" || row.PendingEffort == nil || *row.PendingEffort != "high" || !row.EffortChangeFailed {
		t.Fatalf("effort status lost: %+v", row)
	}
}

// A Just finished row stays one on its summary row (#9751): the apps' lists are mostly summary rows, and the web drops
// what a summary row leaves out of work.
func TestRuntimeSummaryKeepsJustFinished(t *testing.T) {
	got := RuntimeSummary(proto.Session{SessionID: "done", State: proto.StateIdle,
		Work: &proto.WorkState{Phase: proto.WorkDone, Line: "Merged", JustFinished: true}})
	b, err := json.Marshal(&got)
	if err != nil || !strings.Contains(string(b), `"just_finished":true`) {
		t.Fatalf("%s %v", b, err)
	}
}

func TestRuntimeSummaryKeepsUnseenResultWithCards(t *testing.T) {
	row := RuntimeSummary(proto.Session{Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 2, UnseenResult: true})
	data, err := json.Marshal(&row)
	if err != nil || !strings.Contains(string(data), `"unseen_result":true`) || row.PendingInteractions != 2 || row.State != proto.StateNeedsYou {
		t.Fatalf("summary: %s (%v)", data, err)
	}
}

// Web uses the same conversation identity in the sidebar summary and in the full chat.
func TestRuntimeSummaryAgyConversationID(t *testing.T) {
	const conversation = "agy-aaaaaaaa-0000-4000-8000-000000000001"
	pane := proto.Session{Agent: "agy", SessionID: "agy-w6g-p6", PaneID: "w6g:p6"}
	pane.SetAliases([]string{conversation, "agy-w1-p1"})
	for _, row := range []any{pane, RuntimeSummary(pane)} {
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		var got proto.Session
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.SessionID != pane.SessionID || got.ConversationID() != conversation || !proto.SessionNamesID(got, "agy-w1-p1") || got.SourceThreadID != "" {
			t.Fatalf("lost AGY routing or conversation identity in %T: %s", row, raw)
		}
	}
}

func TestRuntimeSummaryKeepsBypassPending(t *testing.T) {
	body, err := json.Marshal(RuntimeSummary(proto.Session{BypassPending: true}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if got, ok := fields["bypass_pending"]; !ok || got != true {
		t.Fatalf("summary lost the queued restart: %s", body)
	}
}

func TestRuntimeSummaryKeepsForegroundStall(t *testing.T) {
	stamp := proto.UnixTime32Of(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	for _, since := range []proto.UnixTime32{0, stamp} {
		body, err := json.Marshal(RuntimeSummary(proto.Session{Status: proto.StatusWorking, ForegroundStalledSince: since}))
		if err != nil {
			t.Fatal(err)
		}
		var got proto.Session
		if err := json.Unmarshal(body, &got); err != nil || got.ForegroundStalledSince != since {
			t.Fatalf("summary foreground stall = %v, want %v: %v", got.ForegroundStalledSince, since, err)
		}
	}
}

// A session in the computer's home space keeps its space role in the summary row, as clients group it by that and
// never by its space's label (#24420).
func TestRuntimeSummaryKeepsSpaceRole(t *testing.T) {
	body, err := json.Marshal(RuntimeSummary(proto.Session{SpaceID: "w3", SpaceName: "Persona ~/", SpaceRole: proto.SessionSpaceHome}))
	if err != nil {
		t.Fatal(err)
	}
	var got proto.Session
	if err := json.Unmarshal(body, &got); err != nil || got.SpaceRole != proto.SessionSpaceHome {
		t.Fatalf("summary lost the space role: %s, %v", body, err)
	}
}

func TestRuntimeSummaryKeepsAutoDegraded(t *testing.T) {
	body, err := json.Marshal(RuntimeSummary(proto.Session{AutoDegraded: true}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if got, ok := fields["auto_degraded"]; !ok || got != true {
		t.Fatalf("summary lost auto_degraded: %s", body)
	}
	cleanBody, err := json.Marshal(RuntimeSummary(proto.Session{AutoDegraded: false}))
	if err != nil {
		t.Fatal(err)
	}
	var cleanFields map[string]any
	if err := json.Unmarshal(cleanBody, &cleanFields); err != nil {
		t.Fatal(err)
	}
	if _, ok := cleanFields["auto_degraded"]; ok {
		t.Fatalf("summary should omit auto_degraded when false: %s", cleanBody)
	}
}

func TestRuntimeSummaryPlanItemsBoundedAndCloned(t *testing.T) {
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	big := make([]proto.PlanStep, 16)
	for i := range big {
		st := proto.PlanStepPending
		if i < 6 {
			st = proto.PlanStepDone
		} else if i == 6 {
			st = proto.PlanStepInProgress
		}
		big[i] = proto.PlanStep{Text: fmt.Sprintf("Step %d\nignored", i+1), Status: st}
	}
	big = append(big, proto.PlanStep{Text: "bad", Status: proto.PlanStepStatus("invalid")})
	origPlan := &proto.PlanInfo{Done: 6, Total: 16, Current: strings.Repeat("p", 200), At: at, Items: big}
	sess := proto.Session{MachineID: "m1", SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Plan: origPlan}

	summary := RuntimeSummary(sess)
	if summary.Plan == nil || summary.Plan.Total != 16 || len(summary.Plan.Items) != proto.PlanItemsMax {
		t.Fatalf("RuntimeSummary plan = %+v", summary.Plan)
	}
	if summary.Plan.Items[0].Text != "Step 4" || summary.Plan.Items[3].Text != "Step 7" {
		t.Fatalf("RuntimeSummary window = %+v", summary.Plan.Items)
	}
	// Must not mutate origPlan.
	if len(origPlan.Items) != 17 || origPlan.Items[0].Text != "Step 1\nignored" {
		t.Fatalf("RuntimeSummary mutated original PlanInfo: %+v", origPlan.Items[0])
	}

	cut := sess
	cut.CutLegacyList()
	if cut.Plan == nil || len(cut.Plan.Items) != proto.PlanItemsMax || cut.Plan.Items[0].Text != "Step 4" {
		t.Fatalf("CutLegacyList plan = %+v", cut.Plan)
	}
	if len(origPlan.Items) != 17 || origPlan.Current != strings.Repeat("p", 200) {
		t.Fatalf("CutLegacyList mutated original PlanInfo")
	}
}

// A turn that is not finished reaches the lists as it is reported: an empty phase, its line, and the row's part of
// the closeout (docs/assistant/agent-work.md "Closeout"). The phase is written out, empty, for the apps that decode
// it as a plain string.
func TestRuntimeSummaryListRowOfAnUnfinishedTurn(t *testing.T) {
	row := RuntimeSummary(proto.Session{SessionID: "s1", State: proto.StateUnread, Work: &proto.WorkState{
		Line: "Not finished: the staging key",
		Closeout: &proto.Closeout{Status: proto.CloseoutNotDone, Missing: "the staging key", Did: []string{"moved the cache"},
			Verified: "untested", Merged: proto.CloseoutNo}}})
	w := row.Work
	if w == nil || w.Phase != "" || w.Line != "Not finished: the staging key" || row.State != proto.StateUnread {
		t.Fatalf("row work %+v state %q", w, row.State)
	}
	if c := w.Closeout; c == nil || c.Status != proto.CloseoutNotDone || c.Missing != "the staging key" || c.Merged != proto.CloseoutNo ||
		len(c.Did) != 0 || c.Verified != "" {
		t.Fatalf("row closeout %+v", w.Closeout)
	}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"work":{"phase":"","line":"Not finished: the staging key"`) {
		t.Fatalf("wire: %s", raw)
	}
}

func TestRuntimeSummaryKeepsCompletedTodoOwnershipSeparate(t *testing.T) {
	session := proto.Session{MachineID: "box", SessionID: "history"}
	session.SetCompletedTodo(&proto.TodoRef{ID: "done", Title: strings.Repeat("x", 400)})
	raw, err := json.Marshal(RuntimeSummary(session))
	if err != nil {
		t.Fatal(err)
	}
	var got proto.Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Todo != nil || got.CompletedTodo() == nil || got.CompletedTodo().ID != "done" || len(got.CompletedTodo().Title) > 256 {
		t.Fatalf("compact ownership: %+v", got)
	}
}

func TestRuntimeSummaryCarriesConversationWorkAndRunningSubagents(t *testing.T) {
	row := RuntimeSummary(proto.Session{
		SessionID: "conversation",
		Assistant: true,
		Work:      &proto.WorkState{Running: 3, NeedsYou: 1, Failed: 2, DoneRecent: 4},
		Subagents: []proto.Subagent{{ID: "a", Running: true}, {ID: "b"}},
	})
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Work struct {
			Running    int `json:"running"`
			NeedsYou   int `json:"needs_you"`
			Failed     int `json:"failed"`
			DoneRecent int `json:"done_recent"`
		} `json:"work"`
		RunningSubagents int `json:"running_subagents"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Work.Running != 3 || got.Work.NeedsYou != 1 || got.Work.Failed != 2 || got.Work.DoneRecent != 4 {
		t.Fatalf("work = %+v", got.Work)
	}
	if got.RunningSubagents != 1 {
		t.Fatalf("running_subagents = %d, want 1", got.RunningSubagents)
	}
}

// A row keeps a coded refusal's start_error whole (the manager's sentence, its remedy last); any other start_error is
// clipped like the rest of a row's error lines.
func TestRuntimeSummaryKeepsACodedStartErrorWhole(t *testing.T) {
	long := strings.Repeat("x", 300)
	if got := RuntimeSummary(proto.Session{StartError: long, StartErrorCode: proto.CodeLauncherMissing}).StartError; got != long {
		t.Errorf("coded: %d runes kept", len([]rune(got)))
	}
	if got := RuntimeSummary(proto.Session{StartError: long}).StartError; len([]rune(got)) != 180 {
		t.Errorf("plain: %d runes kept", len([]rune(got)))
	}
}

// A row says when a subscription's usage limit resets and whether the agent goes on by itself (#1710).
func TestRuntimeSummaryKeepsTheUsageLimitReset(t *testing.T) {
	reset := time.Date(2026, 9, 25, 8, 20, 0, 0, time.UTC)
	row := RuntimeSummary(proto.Session{TurnError: "You've hit your session limit", TurnErrorKind: proto.TurnErrorUsageLimit,
		TurnErrorResetsAt: &reset, TurnErrorResumes: true,
		Work: &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, ResetsAt: reset}})
	if row.TurnErrorResetsAt == nil || !row.TurnErrorResetsAt.Equal(reset) || !row.TurnErrorResumes {
		t.Errorf("turn error: %+v", row.TurnErrorResetsAt)
	}
	if row.Work == nil || row.Work.ResetsAt.IsZero() || !row.Work.ResetsAt.Equal(reset) {
		t.Errorf("work: %+v", row.Work)
	}
}

// By value, by pointer and as a slice element the summary keeps the added pane/waiting/count fields: the pointer and
// slice forms would otherwise pick Session's promoted MarshalJSONTo.
func TestRuntimeSummaryOriginCompatibility(t *testing.T) {
	summary := RuntimeSummary(proto.Session{StartedByPersona: true, Host: "paseo", Background: []proto.BackgroundTask{{ID: "bg"}}})
	for _, v := range []any{summary, &summary, []RuntimeRowSummary{summary}} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if raw[0] == '[' {
			raw = raw[1 : len(raw)-1]
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]any{"started_by_persona": true, "pane_source": "desktop", "host": "paseo", "waiting": true, "background_count": float64(1)} {
			if wire[key] != want {
				t.Fatalf("%s=%v want %v", key, wire[key], want)
			}
		}
	}
}
