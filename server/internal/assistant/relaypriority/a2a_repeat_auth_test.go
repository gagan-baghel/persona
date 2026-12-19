package relaypriority

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// repeatAuthWakeItems mirrors production A2A task 500fd67c on an Antigravity (agy) session. The
// A2A input stays the latest ordinary user item, but the runtime emits a system Wake notice for a
// background-task update between the first approved command and the second permission. The strict
// a2aTurn view therefore ends (non-current) at the Wake boundary even though no new owner turn and
// no turn close occurred. Both permission cards carry no ToolUseID, so AuthInteractions is empty.
func repeatAuthWakeItems() []proto.Item {
	return []proto.Item{
		{Role: "user", Kind: proto.KindText, ClientMsgID: "input-1", Text: "A2A task ..."},
		{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call_a_0", ToolName: "update_steps"},
		{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call_a_1", ToolName: "run_command"},
		{Role: "user", Kind: proto.KindToolResult, ToolUseID: "call_a_0", Text: "OK"},
		{Role: "user", Kind: proto.KindToolResult, ToolUseID: "call_a_1", Text: "Tool is running as a background task"},
		{Role: "assistant", Kind: proto.KindText, Text: "正在拉取摘要页与全文。"},
		{Role: "system", Kind: proto.KindNotice, Wake: true, Text: "后台任务有更新"},
		{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call_b_0", ToolName: "update_steps"},
		{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call_b_1", ToolName: "run_command"},
	}
}

// TestObserveTaskRepeatAuthAcrossSyntheticWake is the #29667 follow-up regression: after an
// auth_required -> working transition, a second pending interaction in the same open owner episode
// must re-enter auth_required even without recorded interaction IDs or ToolUseID linkage.
func TestObserveTaskRepeatAuthAcrossSyntheticWake(t *testing.T) {
	items := repeatAuthWakeItems()
	blocked := proto.Session{Status: proto.StatusBlocked, State: proto.StateNeedsYou, PendingInteractions: 1}

	first := runObservationAuth("working", items[:6], blocked, "", time.Time{}, false, nil)
	if first.state != "auth_required" || first.stale == "" {
		t.Fatalf("first open-turn card did not enter auth: %+v", first)
	}

	working := proto.Session{Status: proto.StatusWorking}
	resumed := runObservationAuth("auth_required", items[:6], working, first.stale, first.clearAt, false, nil)
	if resumed.state != "working" {
		t.Fatalf("resumed session did not return the task to working: %+v", resumed)
	}

	second := runObservationAuth("working", items, blocked, resumed.stale, resumed.clearAt, false, nil)
	if second.state != "auth_required" {
		t.Fatalf("second current-episode card stayed %q instead of re-entering auth_required: %+v", second.state, second)
	}

	// The next observation while the second card is still pending must not append a duplicate event.
	again := runObservationAuth("auth_required", items, blocked, second.stale, second.clearAt, false, nil)
	if again.state != "" || again.persist {
		t.Fatalf("unchanged repeat card emitted another transition/persist: %+v", again)
	}
}

// TestObserveTaskRepeatAuthWinsOverStaleMissingTurnFailure covers the done/needs_you projection,
// which A2AIdle() counts as idle. The original delivery is older than confirmFor, so the generic
// missing-finished-turn failure must not preempt a live pending interaction.
func TestObserveTaskRepeatAuthWinsOverStaleMissingTurnFailure(t *testing.T) {
	items := repeatAuthWakeItems()
	waiting := proto.Session{Status: proto.StatusDone, State: proto.StateNeedsYou, PendingInteractions: 1}
	oldAttempt := time.Now().Add(-40 * time.Minute)
	state, text, _, _, _ := ObserveTask("working", "task-1", "input-1", items, waiting, oldAttempt,
		false, "", time.Time{}, false, nil, 10*time.Minute)
	if state != "auth_required" {
		t.Fatalf("live done/needs_you card was preempted by %q (%s)", state, text)
	}
}

// TestObserveTaskWakeEpisodeDoesNotAbsorbLaterOrdinaryTurn preserves the #29667 protection: a card
// raised by a genuinely later owner turn (a new ordinary user item) must not flip this task to auth
// or steal its closed reply, even when a synthetic Wake marker precedes that turn.
func TestObserveTaskWakeEpisodeDoesNotAbsorbLaterOrdinaryTurn(t *testing.T) {
	blocked := proto.Session{Status: proto.StatusBlocked}
	items := []proto.Item{
		{Role: "user", Kind: proto.KindText, ClientMsgID: "input-1"},
		{Role: "assistant", Kind: proto.KindText, Text: "Done."},
		{Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{TurnID: "t1"}},
		{Role: "system", Kind: proto.KindNotice, Wake: true, Text: "后台任务有更新"},
		{Role: "user", Kind: proto.KindText, Text: "what is the weather"},
		{Role: "assistant", Kind: proto.KindText, Text: "Sunny."},
	}
	got := runObservation("working", items, blocked, "", time.Time{})
	if got.state == "auth_required" {
		t.Fatalf("later ordinary turn card stole auth state: %+v", got)
	}
	if got.state != "completed" || !strings.Contains(got.text, "Done.") {
		t.Fatalf("original closed reply was not preserved: %+v", got)
	}
}

// TestObserveTaskClosedWakeEpisodeDoesNotReenterAuth keeps the narrow boundary: a segment that
// already closed before a synthetic Wake starts a later episode, so its card is not re-attributed
// to the working task.
func TestObserveTaskClosedWakeEpisodeDoesNotReenterAuth(t *testing.T) {
	blocked := proto.Session{Status: proto.StatusBlocked}
	items := []proto.Item{
		{Role: "user", Kind: proto.KindText, ClientMsgID: "input-1"},
		{Role: "assistant", Kind: proto.KindText, Text: "Done."},
		{Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{TurnID: "t1"}},
		{Role: "system", Kind: proto.KindNotice, Wake: true, Text: "后台任务有更新"},
		{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-c", ToolName: "run_command"},
	}
	got := runObservation("working", items, blocked, "", time.Time{})
	if got.state == "auth_required" {
		t.Fatalf("closed turn's later wake episode was absorbed into auth: %+v", got)
	}
}

func TestA2AEpisodeCurrentLatestOrdinaryUserItem(t *testing.T) {
	base := []proto.Item{{Role: "user", Kind: proto.KindText, ClientMsgID: "input-1"}}
	if !a2aEpisodeCurrent(base, "input-1") {
		t.Fatal("input alone must be the current episode")
	}
	withSynthetic := append(append([]proto.Item{}, base...),
		proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1"},
		proto.Item{Role: "system", Kind: proto.KindNotice, Wake: true})
	if !a2aEpisodeCurrent(withSynthetic, "input-1") {
		t.Fatal("tool results and system Wake markers must not end the owner episode")
	}
	injectedUser := append(append([]proto.Item{}, withSynthetic...),
		proto.Item{Role: "user", Kind: proto.KindText, Injected: &proto.Injected{Kind: proto.InjectedSystem}})
	if a2aEpisodeCurrent(injectedUser, "input-1") {
		t.Fatal("a Persona-injected user line must end the task episode")
	}
	laterUser := append(append([]proto.Item{}, withSynthetic...),
		proto.Item{Role: "user", Kind: proto.KindText, Text: "new owner question"})
	if a2aEpisodeCurrent(laterUser, "input-1") {
		t.Fatal("a later ordinary user item must end the task episode")
	}
	if a2aEpisodeCurrent(base, "missing") {
		t.Fatal("missing input must not be current")
	}
}
