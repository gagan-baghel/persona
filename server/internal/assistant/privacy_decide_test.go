package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// G1: In an ordinary registered space, tagging timeout uses only the space's default categories (no card, no
// OwnerProposal). Handing text to one's own custody descendant stays inside the boundary even when tagged sensitive,
// while the health space (whose default category is health) still confirms every hand-off including to its own child.
func TestPrivacyDecideSpaceTimeoutAndCustodyBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, f, store := infoUseService(t)
	s.noInfoTag = false
	f.setHello(func(h *Hello) { h.Assistant.MachineID, h.Assistant.Machines = "qa-machine", []string{"qa-machine"} })
	setSettings(t, s, func(v *Settings) { v.MachineID, v.MainMachineID, v.Main = "qa-machine", "qa-machine", "qa-main" })
	f.setSessions("qa-machine",
		proto.Session{SessionID: "qa-main", MachineID: "qa-machine", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "qa-plain-1", MachineID: "qa-machine", Assistant: true, Space: "qa-plain", Status: proto.StatusIdle},
		proto.Session{SessionID: "qa-health-1", MachineID: "qa-machine", Assistant: true, Space: SpaceHealth, Status: proto.StatusIdle},
	)
	f.setSessions("box",
		proto.Session{SessionID: "child-plain", MachineID: "box", Cwd: "/tmp/research", Status: proto.StatusIdle, IsSubagent: true},
		proto.Session{SessionID: "child-health", MachineID: "box", Cwd: "/tmp/health-sub", Status: proto.StatusIdle, IsSubagent: true},
		proto.Session{SessionID: "stranger-agent", MachineID: "box", Cwd: "/code/app", Status: proto.StatusIdle},
	)
	s.recordSubagentLink("box", "child-plain", "qa-machine", "qa-plain-1", proto.SubagentOriginA2A)
	s.recordSubagentLink("box", "child-health", "qa-machine", "qa-health-1", proto.SubagentOriginA2A)

	// A tagging timeout in an ordinary space uses the general default.
	f.mu.Lock()
	f.infoTagFails = true
	f.mu.Unlock()
	for i := range 2 {
		ok, outcome, err := s.confirmOutboundTo(ctx, "qa-machine", "qa-plain-1", "box", "stranger-agent", false,
			"agent_send", "Summarize the findings.", "summary", nil)
		if err != nil || !ok || outcome != "" {
			t.Fatalf("attempt %d: timeout in ordinary space got ok=%v outcome=%q err=%v", i+1, ok, outcome, err)
		}
	}
	if len(s.pendingQuestions()) != 0 {
		t.Fatalf("timeout in ordinary space raised unexpected card: %+v", s.pendingQuestions())
	}

	// 2. Tagged sensitive text handed to own custody descendant -> inside boundary, no card.
	f.mu.Lock()
	f.infoTagFails = false
	f.infoTag = `{"categories":["legal_id"]}`
	f.mu.Unlock()
	ok, outcome, err := s.confirmOutboundTo(ctx, "qa-machine", "qa-plain-1", "box", "child-plain", false,
		"agent_send", "Placeholder ID TEST-0001", "summary", nil)
	if err != nil || !ok || outcome != "" {
		t.Fatalf("sensitive text to own custody descendant got ok=%v outcome=%q err=%v", ok, outcome, err)
	}

	if ok, _, err := s.confirmOutbound(ctx, "qa-machine", "qa-main", "task_create", "Local task", "summary", nil); err != nil || !ok {
		space, known := s.selfSpace(context.Background(), "qa-main")
		t.Fatalf("local task: allowed=%v err=%v space=%q known=%v", ok, err, space, known)
	}
	if err := store.AddInfoCategories(ctx, db.InfoCategoryConversation, "qa-main", []string{"legal_id"}, db.InfoCategoryByUser, ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ source, machine, target, tool, text string }{
		{"qa-main", "", "", "task_create", "Placeholder ID TEST-0001"},
		{"qa-plain-1", "box", "stranger-agent", "agent_send", "Placeholder ID TEST-0001"},
		{"qa-health-1", "box", "child-health", "agent_send", "Sleep duration 7h"},
		{"qa-health-1", "", "", "task_create", "Sleep duration 7h"},
		{"qa-main", "qa-machine", "qa-health-1", "a2a_send", "Placeholder ID TEST-0001"},
		{"qa-main", "", "", "message_send", "Placeholder ID TEST-0001"},
	} {
		done := make(chan bool, 1)
		go func() {
			allowed, _, callErr := s.confirmOutboundTo(ctx, "qa-machine", tc.source, tc.machine, tc.target, false, tc.tool, tc.text, "summary", nil)
			done <- allowed && callErr == nil
		}()
		card, got := awaitCard(s)
		if !got || !card.OwnerProposal || card.ToolName != tc.tool || card.SessionID != tc.source {
			t.Fatalf("expected private approval for %+v, got %+v", tc, card)
		}
		if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":false}`)}); err != nil {
			t.Fatal(err)
		}
		if <-done {
			t.Fatalf("declined transfer succeeded for %+v", tc)
		}
	}
}

// G5: A space's task_plan does not revert to waiting for Start on tagging timeout, and supervisor auto-start checks
// whether the dispatching conversation holds a supervision role whose capability ceiling covers the plan (preserving
// user-configured Start gates).
func TestSpaceTaskPlanTimeoutAndCapabilityCeilingAutoStart(t *testing.T) {
	ctx := context.Background()
	st := &planStartInfoStore{
		profileTaskStore: &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}},
		tracks:           []db.Track{{Slug: "qa-plain", Kind: trackKindSpace, Template: trackTemplateSpace}},
		info:             &infoCategoryMemStore{trackRegistryStore: &trackRegistryStore{memStore: &memStore{}}},
	}
	s, f := newQuietServiceOn(t, st)
	f.infoTagModel, f.infoTagFails = true, true
	s.noInfoTag = false
	setSettings(t, s, func(v *Settings) {
		v.MachineID, v.Main = "server", "conv1"
	})
	f.mu.Lock()
	f.known["space-member"], f.known["space-lead"] = true, true
	f.mu.Unlock()
	f.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "space-member", MachineID: "server", Assistant: true, Space: "qa-plain", Status: proto.StatusIdle},
		proto.Session{SessionID: "space-lead", MachineID: "server", Assistant: true, Space: "qa-plain", PermissionMode: "acceptEdits", Status: proto.StatusIdle},
	)
	f.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: "Proceed"})
	spaceSupervised(s, "qa-plain", "space-lead")
	task := PlanTask{UserRequested: true}
	s.applyTaskDispatchDefaults(ctx, "space-lead", "space-lead", &task, nil)
	if task.Audience != db.AudienceAutonomous || task.DirectionID != "" {
		t.Fatal(task.Audience, task.DirectionID)
	}
	msg := relayMsg{Tool: superviseTool, Signals: encodeDigestSignals([]superviseSignal{{Kind: sigNeedsYou}})}
	if space, _, _ := s.contextSpace(ctx, ContextParams{SessionID: "space-lead"}, false); space != "qa-plain" || !s.supervisionRoleOf(ctx, "space-lead").IsLeader() || s.liveSideSupervisor(ctx, "space-lead") || !s.shouldHoldSupervisionPushes(ctx, "space-lead", msg) || s.shouldHoldSupervisionPushes(ctx, "space-member", msg) {
		t.Fatal("USM-02: space, role or push policy")
	}

	// 1. Read-only task_plan from an ordinary space conversation auto-starts even when tagging fails/times out.
	roArgs := planArgsWithOverrides(t, map[string]any{
		"title": "Read space notes", "cwd": "/code/space-ro", "readonly": true, "permission": "plan",
	})
	res, err := s.taskPlanFrom(ctx, "server", "space-member", roArgs, nil)
	if err != nil {
		t.Fatalf("readonly space task_plan: %v", err)
	}
	if !strings.Contains(res, "without asking") {
		t.Fatalf("readonly space task_plan reverted to Start card on tagging timeout: %s", res)
	}
	// 2. Space lead with acceptEdits (workspace) ceiling auto-starts a workspace writable plan.
	workspaceArgs := planArgsWithOverrides(t, map[string]any{"title": "Edit space report", "cwd": "/code/space-ws", "permission": "default"})
	res, err = s.taskPlanFrom(ctx, "server", "space-lead", workspaceArgs, nil)
	if err != nil {
		t.Fatalf("space lead workspace task_plan: %v", err)
	}
	if !strings.Contains(res, "without asking") {
		t.Fatalf("space lead within capability ceiling did not auto-start: %s", res)
	}
	ownerArgs := planArgsWithOverrides(t, map[string]any{
		"title": "Pay for a space service", "cwd": "/code/space-pay", "permission": "default", "owner_step": "money",
	})
	res, err = s.taskPlanFrom(ctx, "server", "space-lead", ownerArgs, nil)
	if err != nil || strings.Contains(res, "without asking") || !strings.Contains(res, "needs the user's Start") {
		t.Fatalf("space supervisor owner_step bypassed Start: %s %v", res, err)
	}
	bypassArgs := planArgsWithOverrides(t, map[string]any{
		"title": "Deploy service", "cwd": "/code/space-bypass", "readonly": false, "permission": "bypassPermissions",
	})
	promptingCtx := devicewire.WithSourcePermission(ctx, testSourcePermission("space-lead", "task_plan", bypassArgs, "prompting"))
	res, err = s.taskPlanFrom(promptingCtx, "server", "space-lead", bypassArgs, nil)
	if err != nil {
		t.Fatalf("space lead over-ceiling task_plan: %v", err)
	}
	if strings.Contains(res, "without asking") || !strings.Contains(res, "needs the user's Start") {
		t.Fatalf("over-ceiling plan auto-started instead of waiting for Start: %s", res)
	}
	// 4. An ordinary space conversation and a registered guest, even the named supervisor, do not gain lead authority.
	for _, guest := range []bool{false, true} {
		session := "space-member"
		if guest {
			session = "space-lead"
			if err := s.guestSet(ctx, "server", session, []string{"kb_read"}); err != nil {
				t.Fatal(err)
			}
		}
		args := planArgsWithOverrides(t, map[string]any{
			"title": "Write a separate space report", "cwd": "/code/space-boundary", "readonly": false, "permission": "default",
		})
		res, err = s.taskPlanFrom(ctx, "server", session, args, nil)
		if err != nil {
			continue // a guest may be refused before planning; it must never auto-start
		}
		if strings.Contains(res, "without asking") || !strings.Contains(res, "needs the user's Start") {
			t.Fatalf("guest=%v session %s gained supervisor start authority: %s", guest, session, res)
		}
	}
}
