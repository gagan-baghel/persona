//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// routedRoute returns the durable route recorded for card id.
func routedRoute(t *testing.T, e *routeEnv, id string) askRoute {
	t.Helper()
	e.s.fleet.mu.Lock()
	defer e.s.fleet.mu.Unlock()
	p := e.s.fleet.interactions[id]
	if p == nil || p.route == nil {
		t.Fatalf("card %s has no durable route", id)
	}
	return *p.route
}

// scheduledRoutineRouteEnv builds the reported dead-end topology: a repeating
// routine runs in its own independent Assistant conversation (scheduled-run on the
// hub machine), bound to the schedule, with a patrol-marked current turn. The
// routing layer hands its ordinary permission card to the main conversation conv1
// through the durable non-owner route ("Non-owner card ... routed to you").
func scheduledRoutineRouteEnv(t *testing.T) (*routeEnv, proto.Interaction) {
	t.Helper()
	e, ix := unattendedPermissionEnv(t, "")
	sc := e.s.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks = append(sc.Tasks, schedule.Task{
		ID: "task_daily_report", Title: "Daily report", Prompt: "inspect status",
		Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true,
		RunMachineID: "server", RunSessionID: ix.SessionID,
	})
	sc.Mu.Unlock()
	return e, ix
}

// TestRoutedScheduledPermissionAfterTurnReclassification is the reported
// contradiction: the card was durably routed to main as an unattended scheduled
// permission, but by the time main's reviewer answers the latest turn reads as
// owner input (the owner joined the routine conversation). On the old admission
// gate both Allow and Deny fell through to the blanket assistant-conversation
// refusal ("that interaction belongs to an assistant conversation; only the user
// answers it"), leaving the card stuck with a reviewer the router had named.
// The durable route now admits the call to the routed checks: Allow still needs
// the current unattended proof (it is refused with the proof error), while Deny
// executes nothing and closes the card as the assistant reviewer's decision.
func TestRoutedScheduledPermissionAfterTurnReclassification(t *testing.T) {
	e, ix := scheduledRoutineRouteEnv(t)
	done := e.raise(ix)
	e.noticeWith("conv1", "interaction_id="+ix.ID)
	if route := routedRoute(t, e, ix.ID); len(route.ladder) != 1 || route.ladder[0] != "conv1" {
		t.Fatalf("route ladder = %v, want [conv1]", route.ladder)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the unattended scheduled card was pushed to the owner at routing")
	}

	// The current turn re-reads as an owner message after routing.
	e.f.mu.Lock()
	e.f.items = []proto.Item{{ID: "owner-late", Role: "user", Kind: proto.KindText,
		ClientMsgID: "owner-msg-1", Text: "Actually run this with my own approval"}}
	e.f.mu.Unlock()

	allowArgs := map[string]any{"machine": ix.MachineID, "session_id": ix.SessionID,
		"interaction_id": ix.ID, "allow": true, "reason": "Reviewed the command"}
	_, err := runJSON(t, e.s, "conv1", "interaction_answer", allowArgs)
	if err == nil {
		t.Fatal("main allowed after the current turn became owner input")
	}
	if strings.Contains(err.Error(), "belongs to an assistant conversation") {
		t.Fatalf("the routed reviewer hit the routing/answer contradiction: %v", err)
	}
	if !strings.Contains(err.Error(), "cannot approve this interaction without its current unattended input") {
		t.Fatalf("allow error = %v, want the current-unattended-proof refusal", err)
	}
	if _, pending := e.s.pendingIx(ix.ID); !pending {
		t.Fatal("the proof refusal resolved the pending card")
	}
	select {
	case got := <-done:
		t.Fatalf("the proof refusal completed the card: %+v", got)
	default:
	}

	// The designated reviewer's denial is still valid and executes nothing.
	denyArgs := map[string]any{"machine": ix.MachineID, "session_id": ix.SessionID,
		"interaction_id": ix.ID, "allow": false, "reason": "Use a simpler diagnostic command"}
	res, err := runJSON(t, e.s, "conv1", "interaction_answer", denyArgs)
	if err != nil {
		t.Fatalf("the routed reviewer's denial was refused: %v", err)
	}
	if !strings.Contains(res, "Denied") {
		t.Fatalf("deny result = %q", res)
	}
	got := answerOf(t, done)
	if got.Allow == nil || *got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
		t.Fatalf("the denial lost the reviewer's authority: %+v", got)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the reviewer's denial pushed the card back to the owner")
	}
}

// TestRoutedScheduledPermissionToMainAllows locks the report's normal topology:
// no leader is configured, the main conversation conv1 is the sole supervisor,
// and a schedule-bound routine's patrol turn keeps its unattended provenance.
// Main's Allow is the assistant reviewer's decision and reaches the agent.
func TestRoutedScheduledPermissionToMainAllows(t *testing.T) {
	e := newRouteEnv(t, nil, false)
	routine := proto.Session{SessionID: "routine-run", MachineID: "server", Cwd: assistantHome,
		Assistant: true, Status: proto.StatusWorking}
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		routine,
	}
	e.f.known["routine-run"] = true
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)
	e.f.mu.Lock()
	e.f.items = []proto.Item{{ID: "routine-input", Role: "user", Kind: proto.KindText,
		Text: "Inspect the daily report", Source: &proto.MessageSource{Kind: proto.SourcePatrol}}}
	e.f.mu.Unlock()
	sc := e.s.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks = append(sc.Tasks, schedule.Task{ID: "task_routine", Title: "Daily report", Prompt: "inspect status",
		Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true,
		RunMachineID: "server", RunSessionID: "routine-run"})
	sc.Mu.Unlock()

	ix := askPermission("ix_routine_main", "routine-run")
	ix.MachineID, ix.SessionTitle = "server", "assistant"
	ix.ToolInput, _ = json.Marshal(map[string]string{"command": unattendedCommand})
	done := e.raise(ix)
	e.noticeWith("conv1", "interaction_id="+ix.ID)
	if route := routedRoute(t, e, ix.ID); len(route.ladder) != 1 || route.ladder[0] != "conv1" {
		t.Fatalf("route ladder = %v, want [conv1]", route.ladder)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the scheduled routine permission was pushed to the owner")
	}

	res, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": ix.MachineID, "session_id": ix.SessionID, "interaction_id": ix.ID,
		"allow": true, "reason": "Read-only inspection reviewed",
	})
	if err != nil {
		t.Fatalf("main's routed allow was refused: %v", err)
	}
	if !strings.Contains(res, "Allowed") {
		t.Fatalf("allow result = %q", res)
	}
	got := answerOf(t, done)
	if got.Allow == nil || !*got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
		t.Fatalf("main's answer lost the assistant-reviewer authority: %+v", got)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("main's allow pushed the card to the owner")
	}
}

// TestTaskLadderRoutedRoutineCardAnswerable covers the other route builder: a
// schedule-origin routine conversation linked to a supervised to-do reaches its
// leader through askLadder while the live turn reads as owner input, so the
// activeInternalCard admission is false at answer time. The durable ladder route
// still names the leader; the call must reach the routed decision checks instead
// of the assistant-conversation rejection. Allow stays blocked by the current
// unattended proof; Deny resolves as the reviewer's decision.
func TestTaskLadderRoutedRoutineCardAnswerable(t *testing.T) {
	e, ix := unattendedPermissionEnv(t, OriginTask)
	if err := e.s.linkTodoAgent(context.Background(), e.todo.ID, "server", ix.SessionID,
		"Daily report", assistantHome, "claude"); err != nil {
		t.Fatal(err)
	}
	e.f.mu.Lock()
	e.f.items = []proto.Item{{ID: "owner-input", ClientMsgID: "owner-message", Role: "user",
		Kind: proto.KindText, Text: "Please run this now"}}
	e.f.mu.Unlock()

	done := e.raise(ix)
	e.noticeWith("lead1", "interaction_id="+ix.ID)
	route := routedRoute(t, e, ix.ID)
	if len(route.ladder) == 0 || route.ladder[0] != "lead1" {
		t.Fatalf("task ladder = %v, want lead1 as the first rung", route.ladder)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the ladder-routed card was also pushed to the owner")
	}

	allowArgs := map[string]any{"machine": ix.MachineID, "session_id": ix.SessionID,
		"interaction_id": ix.ID, "allow": true, "reason": "review"}
	_, err := runJSON(t, e.s, "lead1", "interaction_answer", allowArgs)
	if err == nil {
		t.Fatal("the leader allowed an owner-current turn without current unattended proof")
	}
	if strings.Contains(err.Error(), "belongs to an assistant conversation") {
		t.Fatalf("the ladder-routed reviewer hit the contradiction: %v", err)
	}
	if !strings.Contains(err.Error(), "cannot approve this interaction without its current unattended input") {
		t.Fatalf("allow error = %v, want the current-unattended-proof refusal", err)
	}

	denyArgs := map[string]any{"machine": ix.MachineID, "session_id": ix.SessionID,
		"interaction_id": ix.ID, "allow": false, "reason": "Use a safer command"}
	if _, err := runJSON(t, e.s, "lead1", "interaction_answer", denyArgs); err != nil {
		t.Fatalf("the ladder-routed reviewer's denial was refused: %v", err)
	}
	got := answerOf(t, done)
	if got.Allow == nil || *got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
		t.Fatalf("the ladder reviewer's denial = %+v", got)
	}
}

// TestUnroutedAssistantConversationAnswerStillRefused pins the owner-only
// boundary from #17771: an interactive owner side conversation with no durable
// route stays on the owner's approval path, and Main's interaction_answer still
// receives the explicit assistant-conversation refusal. The route-authority
// admission must not widen to cards the router never handed over.
func TestUnroutedAssistantConversationAnswerStillRefused(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	side := proto.Session{SessionID: "side-conv-1", MachineID: "server", Cwd: assistantHome,
		Assistant: true, Status: proto.StatusWorking}
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		side,
	}
	e.f.known["side-conv-1"] = true
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)

	ix := askPermission("ix_side_unrouted", "side-conv-1")
	ix.MachineID = "server"
	ix.ToolInput = json.RawMessage(`{"command":"mkdir -p notes"}`)
	done := e.raise(ix)
	waitFor(t, "card shown on apps", func() bool { _, ok := e.shown(ix.ID); return ok })
	e.settle()
	if e.lastShown(ix.ID).Delegating {
		t.Fatal("interactive side card was delegated to a reviewer")
	}
	if n := e.pushesOf(ix.ID); n != 0 {
		t.Fatalf("interactive side card owner pushes = %d, want 0", n)
	}

	_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": "server", "session_id": "side-conv-1", "interaction_id": ix.ID, "allow": true,
	})
	if err == nil || !strings.Contains(err.Error(), "that interaction belongs to an assistant conversation; only the user answers it") {
		t.Fatalf("unrouted assistant card answer error = %v, want the owner-only refusal", err)
	}
	if _, pending := e.s.pendingIx(ix.ID); !pending {
		t.Fatal("the refused answer resolved the card")
	}
	select {
	case got := <-done:
		t.Fatalf("the refused answer completed the card: %+v", got)
	default:
	}

	allow := true
	if err := e.s.resolve(ix.ID, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	answerOf(t, done)
}

// conversationTurn is a hub-injected message from another conversation: the turn
// that opened the reported supervisor permission, not an owner message.
func conversationTurn() proto.Item {
	return proto.Item{ID: "conversation-input", Role: "user", Kind: proto.KindText,
		Text:   "Continue the maintenance check",
		Source: &proto.MessageSource{Kind: proto.SourceConversation}}
}

// supervisorReviewCard raises a leader conversation's own Bash permission while turn
// is current, and waits until the durable route names the main conversation.
// lead-supervisor-01 is long enough for findAgent.
func supervisorReviewCard(t *testing.T, id string, turn proto.Item) (*routeEnv, proto.Interaction, <-chan proto.Resolution) {
	t.Helper()
	e := newRouteEnv(t, nil, true)
	const leadSID = "lead-supervisor-01"
	lead := proto.Session{SessionID: leadSID, MachineID: "server", Cwd: assistantHome,
		Assistant: true, Status: proto.StatusIdle}
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		lead,
	}
	e.f.known[leadSID] = true
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)
	setSettings(t, e.s, func(v *Settings) { v.Leaders = []string{leadSID} })
	e.f.mu.Lock()
	e.f.items = []proto.Item{turn}
	e.f.mu.Unlock()

	ix := selfPermission(id, leadSID)
	done := e.raise(ix)
	e.noticeWith("conv1", "interaction_id="+ix.ID)
	if route := routedRoute(t, e, ix.ID); len(route.ladder) != 1 || route.ladder[0] != "conv1" {
		t.Fatalf("route ladder = %v, want [conv1]", route.ladder)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the background supervisor permission was pushed to the owner")
	}
	return e, ix, done
}

// TestRoutedSupervisorPermissionAnswerableWhilePending is the reported review:
// a supervising conversation's permission, opened by another conversation rather
// than the owner, is on the main conversation's durable route and still pending.
// Main's denial answers it. An Allow on a second card answers it too, because the
// turn is still not the owner's.
func TestRoutedSupervisorPermissionAnswerableWhilePending(t *testing.T) {
	t.Run("deny", func(t *testing.T) {
		e, ix, done := supervisorReviewCard(t, "ix_supervisor_pending_deny", conversationTurn())
		res, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
			"machine": "server", "session_id": ix.SessionID, "interaction_id": ix.ID,
			"allow": false, "reason": "Split the command so the gate can see it",
		})
		if err != nil {
			t.Fatalf("the designated reviewer was refused while the card was pending: %v", err)
		}
		if !strings.Contains(res, "Denied") {
			t.Fatalf("deny result = %q", res)
		}
		got := answerOf(t, done)
		if got.Allow == nil || *got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
			t.Fatalf("denial = %+v", got)
		}
	})
	t.Run("allow", func(t *testing.T) {
		e, ix, done := supervisorReviewCard(t, "ix_supervisor_pending_allow", conversationTurn())
		res, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
			"machine": "server", "session_id": ix.SessionID, "interaction_id": ix.ID,
			"allow": true, "reason": "The maintenance check is in scope",
		})
		if err != nil {
			t.Fatalf("the designated reviewer was refused while the card was pending: %v", err)
		}
		if !strings.Contains(res, "Allowed") {
			t.Fatalf("allow result = %q", res)
		}
		got := answerOf(t, done)
		if got.Allow == nil || !*got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
			t.Fatalf("allow = %+v", got)
		}
	})
}

// TestRoutedSupervisorPermissionDenialAfterOwnerTurn is the #19274 contradiction
// for a supervisor source. The card was routed while the turn was a background
// round. Before the reviewer answers, the latest turn re-reads as the owner's, so
// activeInternalCard is false while the route still names main. Allow stays the
// owner's (#18719). Denial executes nothing and closes the card.
func TestRoutedSupervisorPermissionDenialAfterOwnerTurn(t *testing.T) {
	e, ix, done := supervisorReviewCard(t, "ix_supervisor_owner_flip", supervisionInput())
	e.f.mu.Lock()
	e.f.items = []proto.Item{ownerInput()}
	e.f.mu.Unlock()

	_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": "server", "session_id": ix.SessionID, "interaction_id": ix.ID,
		"allow": true, "reason": "Reviewed by main",
	})
	if err == nil || !strings.Contains(err.Error(), "that interaction belongs to an assistant conversation; only the user answers it") {
		t.Fatalf("allow after the owner joined = %v, want the owner-only refusal", err)
	}
	if _, pending := e.s.pendingIx(ix.ID); !pending {
		t.Fatal("the refused allow resolved the pending card")
	}

	res, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": "server", "session_id": ix.SessionID, "interaction_id": ix.ID,
		"allow": false, "reason": "Split the command so the gate can see it",
	})
	if err != nil {
		t.Fatalf("the routed reviewer's denial was refused after the owner joined: %v", err)
	}
	if !strings.Contains(res, "Denied") {
		t.Fatalf("deny result = %q", res)
	}
	got := answerOf(t, done)
	if got.Allow == nil || *got.Allow || got.AnsweredBy != proto.AnsweredByAssistant || got.UserAllowed() {
		t.Fatalf("denial = %+v", got)
	}
}

// TestRoutedSupervisorPermissionReportsUserResolution: the owner resolves the
// routed card before the reviewer answers. The tool says the user handled it and
// the result, not that only the user can answer an assistant conversation.
func TestRoutedSupervisorPermissionReportsUserResolution(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		word := "denied"
		if allowed {
			word = "allowed"
		}
		t.Run(word, func(t *testing.T) {
			e, ix, done := supervisorReviewCard(t, "ix_supervisor_user_"+word, conversationTurn())
			decision := allowed
			if err := e.s.resolve(ix.ID, proto.Resolution{Allow: &decision}); err != nil {
				t.Fatal(err)
			}
			got := answerOf(t, done)
			if got.Allow == nil || *got.Allow != allowed || got.AnsweredBy != "" || allowed && !got.UserAllowed() {
				t.Fatalf("owner resolution = %+v, allow %v", got, got.Allow)
			}
			_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
				"machine": "server", "session_id": ix.SessionID, "interaction_id": ix.ID,
				"allow": false, "reason": "too late",
			})
			if err == nil {
				t.Fatal("answering a card the user already resolved succeeded")
			}
			if strings.Contains(err.Error(), "only the user answers it") {
				t.Fatalf("a user resolution was reported as an assistant-conversation refusal: %v", err)
			}
			want := "was already handled by the user: " + word
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

// TestScheduleBoundSupervisorOwnerPermissionStillRefused pins the #18719 boundary against the route-backed admission. A
// schedule created from a supervising conversation keeps that conversation as Task.SessionID unless the run asks for a
// fresh conversation (schedule.go: the one-shot follow-up binding), so unattendedAssistantConversation matches a
// supervisor source too. A permission raised in that supervisor's background round is durably routed to main (an
// internal reviewer never sends a supervisor's own card downwards); when the owner messages the supervisor conversation
// before main answers, the latest turn is owner-started and the card is the owner's under #18719. Main's Allow must
// then fall through to the assistant-conversation refusal, never be admitted by the schedule-binding disjunct with the
// supervisor unattended proof skipped.
func TestScheduleBoundSupervisorOwnerPermissionStillRefused(t *testing.T) {
	e := newRouteEnv(t, nil, true) // conv1 = main; the default env also has the short-id lead1
	// Use a real-shape leader conversation id (the answer path resolves session ids
	// through findAgent, which requires the id's first characters).
	const leadSID = "lead-supervisor-01"
	lead := proto.Session{SessionID: leadSID, MachineID: "server", Cwd: assistantHome,
		Assistant: true, Status: proto.StatusIdle}
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		lead,
	}
	e.f.known[leadSID] = true
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)
	setSettings(t, e.s, func(v *Settings) { v.Leaders = []string{leadSID} })

	// The schedule is bound to the leader conversation itself (the
	// Task.SessionID binding a follow-up created from that conversation keeps).
	sc := e.s.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks = append(sc.Tasks, schedule.Task{
		ID: "task_lead_followup", Title: "Leader follow-up", Prompt: "continue the review",
		Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true,
		MachineID: "server", SessionID: leadSID,
	})
	sc.Mu.Unlock()

	// The raising turn is a background supervision round: at routing time the
	// card is not owner-started, so the #18719 owner shortcut does not fire and
	// the card is handed to main with a durable route.
	e.f.mu.Lock()
	e.f.items = []proto.Item{supervisionInput()}
	e.f.mu.Unlock()

	ix := selfPermission("ix_lead_schedule_owner", leadSID)
	done := e.raise(ix)
	e.noticeWith("conv1", "interaction_id="+ix.ID)
	if route := routedRoute(t, e, ix.ID); len(route.ladder) != 1 || route.ladder[0] != "conv1" {
		t.Fatalf("route ladder = %v, want [conv1]: a leader's own card goes to main", route.ladder)
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("the background-round supervisor card was pushed to the owner at routing")
	}

	// The owner messages the leader conversation before the reviewer answers.
	e.f.mu.Lock()
	e.f.items = []proto.Item{ownerInput()}
	e.f.mu.Unlock()

	_, err := runJSON(t, e.s, "conv1", "interaction_answer", map[string]any{
		"machine": "server", "session_id": leadSID, "interaction_id": ix.ID,
		"allow": true, "reason": "Reviewed by main",
	})
	if err == nil {
		t.Fatal("main allowed an owner-started supervisor permission that #18719 reserves for the owner")
	}
	if !strings.Contains(err.Error(), "that interaction belongs to an assistant conversation; only the user answers it") {
		t.Fatalf("main's allow error = %v, want the owner-only assistant-conversation refusal", err)
	}
	if _, pending := e.s.pendingIx(ix.ID); !pending {
		t.Fatal("the refused answer resolved the pending card")
	}
	select {
	case got := <-done:
		t.Fatalf("the refused answer completed the card: %+v", got)
	default:
	}
}

// TestRoutedRoutineNonPermissionCardOwnerFlipRefused pins the round-2 P2 boundary:
// the route-backed admission is scoped to the permission cards this PR fixes
// (#19274). A schedule/origin-bound routine's terminal screen or ordinary question
// is ladder-routed while its turn is unattended, but the current-unattended-input
// re-proof exists only on the permission branch; after the owner messages that
// routine conversation the reviewer must not answer the screen/question through
// the route-backed disjunct. The card stays on the activeInternalCard boundary and
// falls through to the assistant-conversation refusal, pending and unresolved.
func TestRoutedRoutineNonPermissionCardOwnerFlipRefused(t *testing.T) {
	cases := []struct {
		name   string
		ix     func() proto.Interaction
		answer map[string]any
	}{
		{
			name: "screen",
			ix: func() proto.Interaction {
				ix := commandScreen("ix_routine_screen_owner", "scheduled-run")
				ix.MachineID = "server"
				return ix
			},
			answer: map[string]any{"answers": map[string]any{"Do you want to proceed?": "Yes"}},
		},
		{
			name: "question",
			ix: func() proto.Interaction {
				ix := askQuestion("ix_routine_question_owner", "scheduled-run")
				ix.MachineID = "server"
				ix.Questions = []proto.Question{{Question: "Which branch should the routine use?",
					Options: []proto.QuestionOption{{Label: "main"}, {Label: "feature"}}}}
				return ix
			},
			answer: map[string]any{"answers": map[string]any{"Which branch should the routine use?": "main"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := unattendedPermissionEnv(t, OriginTask)
			if err := e.s.linkTodoAgent(context.Background(), e.todo.ID, "server", "scheduled-run",
				"Daily report", assistantHome, "claude"); err != nil {
				t.Fatal(err)
			}
			settleOriginsBackfill(t, e.s) // the link's publication follows up before the agent blocks on its card
			// The env's current turn is the patrol round (unattended) at routing time.
			ix := tc.ix()
			// Its agent waits on the card, so its row says blocked; a screen card of a working agent is dropped.
			list, _ := e.d.Sessions("server")
			list[slices.IndexFunc(list, func(s proto.Session) bool { return s.SessionID == ix.SessionID })].Status = proto.StatusBlocked
			e.d.setSessions("server", list)
			done := e.raise(ix)
			e.noticeWith("lead1", "interaction_id="+ix.ID)
			if route := routedRoute(t, e, ix.ID); len(route.ladder) == 0 || route.ladder[0] != "lead1" {
				t.Fatalf("ladder = %v, want lead1 as the first rung", route.ladder)
			}
			if e.pushesOf(ix.ID) != 0 {
				t.Fatal("the routine non-permission card was pushed to the owner at routing")
			}

			// The owner takes over the routine conversation before the reviewer answers.
			e.f.mu.Lock()
			e.f.items = []proto.Item{{ID: "owner-late", Role: "user", Kind: proto.KindText,
				ClientMsgID: "owner-msg-routine", Text: "I am here now; ask me directly"}}
			e.f.mu.Unlock()

			args := map[string]any{"machine": "server", "session_id": "scheduled-run",
				"interaction_id": ix.ID, "reason": "reviewer pick after owner turn"}
			for k, v := range tc.answer {
				args[k] = v
			}
			_, err := runJSON(t, e.s, "lead1", "interaction_answer", args)
			if err == nil {
				t.Fatalf("lead1 answered the routed %s card after the owner's latest turn", tc.name)
			}
			if !strings.Contains(err.Error(), "that interaction belongs to an assistant conversation; only the user answers it") {
				t.Fatalf("%s answer error = %v, want the owner-only assistant-conversation refusal", tc.name, err)
			}
			if _, pending := e.s.pendingIx(ix.ID); !pending {
				t.Fatal("the refused answer resolved the pending card")
			}
			select {
			case got := <-done:
				t.Fatalf("the refused answer completed the card: %+v", got)
			default:
			}
		})
	}
}
