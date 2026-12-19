//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"errors"
	"github.com/nwverse/persona/server/internal/prompts"
	"strings"
	"testing"
	"time"
)

func TestDecisionReplyInterjectsIntoWorkingSupervisor(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	setSupervisorWorking(f)
	s.UserSpoke(context.Background(), SessionRef{MachineID: "server", SessionID: "conv1"}) // owner present; the reply still reaches its live turn
	before := f.sent()
	dispatchSupervisionNow(t, s, g)
	if got := f.sent(); got != before+1 {
		t.Fatalf("assistant sends = %d, want %d", got, before+1)
	}
	p := f.lastSend(t)
	if p["session_id"] != "conv1" || p["interject_background"] != true || p["once_id"] == "" || !strings.Contains(p["text"].(string), "task_decided") {
		t.Fatalf("priority dispatch params = %#v", p)
	}
	a := askOf(s, todo.ID)
	if a == nil || a.AgentReply == nil || a.AgentReply.ToldAt.IsZero() {
		t.Fatalf("accepted dispatch did not mark the reply told: %+v", a)
	}
	if s.queuedFor("conv1") != 0 {
		t.Fatalf("decision reply stayed queued: %d", s.queuedFor("conv1"))
	}
}
func TestDecisionReplyInterjectDoesNotSendAnsweredRound(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	setSupervisorWorking(f)
	if _, isErr := tool(t, s, "task_decided", map[string]any{"todo_id": todo.ID, "option": "直接全量", "said": "Choose the full rollout.", "told_agent": true}); isErr {
		t.Fatal("task_decided rejected the explicit choice")
	}
	before := f.sent()
	ordinary := superviseSignal{Todo: todo.ID, Kind: sigStalled, Key: "fresh-stall", Detail: "no recent progress"}
	dispatchSupervisionNow(t, s, g, ordinary)
	if got := f.sent(); got != before {
		t.Fatalf("stale decision sent %d assistant messages", got-before)
	}
	if a := askOf(s, todo.ID); a == nil || a.AgentReply == nil || !a.AgentReply.ToldAt.IsZero() {
		t.Fatalf("answered round was marked told by stale dispatch: %+v", a)
	}
	if s.queuedFor("conv1") != 1 {
		t.Fatalf("the still-valid ordinary signal did not retain queue behavior: %d", s.queuedFor("conv1"))
	}
}
func TestMixedDecisionDigestInterjectsWithOnlyCurrentEntries(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	setSupervisorWorking(f)
	active, err := s.createTodo(t.Context(), "Active task", "Check the example", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	s.superviseTodo(t.Context(), active.ID, "conv1", []string{"Verified"}, 0)
	ordinary := superviseSignal{Todo: active.ID, Kind: sigStalled, Key: "fresh-stall", Detail: "no recent progress"}
	before := f.sent()
	dispatchSupervisionNow(t, s, g, ordinary)
	if f.sent() != before+1 {
		t.Fatalf("mixed digest assistant sends = %d, want %d", f.sent(), before+1)
	}
	p := f.lastSend(t)
	text, _ := p["text"].(string)
	if p["interject_background"] != true || !strings.Contains(text, "task_decided") || !strings.Contains(text, "no recent progress") {
		t.Fatalf("mixed digest was not rendered and interjected together: %#v", p)
	}
}
func TestDecisionReplyInterjectKeepsOlderQueuedSupervision(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	setSupervisorWorking(f)
	older := superviseSignal{Todo: todo.ID, Kind: sigReview, Key: "older-review"}
	s.queueRelay("conv1", relayMsg{From: superviseTool, FromTitle: "督办", Tool: superviseTool, Text: "older supervision", At: time.Now().Add(-time.Minute)})
	s.supervise.mu.Lock()
	s.supervise.setQueuedLocked("conv1", []superviseSignal{older})
	s.supervise.mu.Unlock()
	dispatchSupervisionNow(t, s, g)
	if queued := queuedRelays(s, "conv1"); len(queued) != 1 || queued[0].Text != "older supervision" {
		t.Fatalf("older relay was lost while the decision interjected: %+v", queued)
	}
	s.supervise.mu.Lock()
	tracked := append([]superviseSignal(nil), s.supervise.queued["conv1"]...)
	s.supervise.mu.Unlock()
	if len(tracked) != 1 || tracked[0].Key != older.Key {
		t.Fatalf("older relay tracking was cleared: %+v", tracked)
	}
}
func TestDecisionReplyInterjectRefusalRemainsRecoverable(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	setSupervisorWorking(f)
	f.mu.Lock()
	f.failAssistant = errors.New("node refused assistant.send")
	f.mu.Unlock()
	before := f.sent()
	dispatchSupervisionNow(t, s, g)
	if a := askOf(s, todo.ID); a == nil || a.AgentReply == nil || !a.AgentReply.ToldAt.IsZero() || a.DueAt.IsZero() {
		t.Fatalf("refused dispatch lost the pending pause: %+v", a)
	}
	if !strings.Contains(strings.Join(pendingKinds(s, todo.ID), ","), sigDecisionReply) {
		t.Fatalf("refused dispatch did not restore the decision reply: %v", pendingKinds(s, todo.ID))
	}
	if f.sent() != before {
		t.Fatalf("refused dispatch recorded an assistant send: %d -> %d", before, f.sent())
	}
	if s.queuedFor("conv1") != 0 {
		t.Fatalf("refused decision left a rendered notice queued: %d", s.queuedFor("conv1"))
	}
}
func TestNonDecisionSupervisionStillQueuesBehindWorkingSupervisor(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	setSupervisorWorking(f)
	g := superviseSignal{Todo: todo.ID, Kind: sigStalled, Key: "ordinary-stall", Detail: "no recent progress"}
	before := f.sent()
	dispatchSupervisionNow(t, s, g)
	if s.queuedFor("conv1") != 1 || f.sent() != before {
		t.Fatalf("ordinary signal bypassed the running turn: queued=%d sends=%d before=%d", s.queuedFor("conv1"), f.sent(), before)
	}
}

// A replacement-reserved conversation (backgroundOutgrown) takes nothing straight, not even a decision reply interjection that would run in an about-to-be-archived conversation.
func TestDecisionReplyInterjectRespectsAReplacement(t *testing.T) {
	s, f, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	s.relays.mu.Lock()
	s.relayLocked(context.Background())
	s.relays.replacing["conv1"] = 1
	s.relays.mu.Unlock()
	before := f.sent()
	dispatchSupervisionNow(t, s, g)
	if got := f.sent(); got != before {
		t.Fatalf("%d assistant messages went into a conversation being replaced", got-before)
	}
}

// The reply entry carries the task's last review and the needs_user that raised the decision; a Fresh background-round message shows it, other messages omit it as before.
func TestFreshDecisionReplyShowsTheLastReview(t *testing.T) {
	s, _, todo := decisionAgentReplyService(t)
	g := pendingDecisionReply(t, s, todo)
	e, ok := s.digestEntry(context.Background(), g, "")
	if !ok || e.Kind != sigDecisionReply || e.AgentReply == nil {
		t.Fatalf("the decision reply's entry: %+v %v", e, ok)
	}
	if e.LastReview == nil || e.LastReview.Verdict != reviewNeedsUser {
		t.Fatalf("the entry's last review: %+v", e.LastReview)
	}
	last := "上次结论（" + e.LastReview.At + "）：" + reviewNeedsUser // i18n-ignore: the supervision message's own words
	render := func(fresh bool) string {
		return prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{e}, Leader: fresh, Background: fresh, Fresh: fresh})
	}
	if text := render(true); !strings.Contains(text, last) || !strings.Contains(text, "task_decided") {
		t.Fatalf("a Fresh decision reply lacks its last review %q:\n%s", last, text)
	}
	if text := render(false); strings.Contains(text, "上次结论") { // i18n-ignore: the supervision message's own words
		t.Fatalf("a decision reply that is not Fresh shows a last review:\n%s", text)
	}
}
