package assistant

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/proto"
	"testing"
	"time"
)

// Supervised workers' auth-link questions/dialogs bypass supervisor routing straight to the owner (not Delegating) and stay unrouted; IxPermission carrying an auth URL is still routed.
func TestAuthLinkQuestionBypassesSupervisorRouting(t *testing.T) {
	t.Run("supervised_worker_question_and_screen_default_supervisor_mode", func(t *testing.T) {
		st := newFleetMem()
		e := newRouteEnv(t, st, true)
		setSettings(t, e.s, func(v *Settings) { v.Leaders = nil })
		now := time.Now().UTC()
		authQ := proto.Interaction{ID: "ix_auth_link_bypass", MachineID: "mac", SessionID: "worker-1", Kind: proto.IxQuestion, CreatedAt: now, ExpiresAt: now.Add(time.Hour), Questions: []proto.Question{{
			Header: "Sign in required", Question: "Please open the authorization link to continue (valid for 5 min): https://auth.example.com/oauth/authorize?state=abc", Options: []proto.QuestionOption{{Label: "Completed sign-in"}}}}}
		done := e.raise(authQ)
		waitFor(t, "auth link question pushed directly to owner", func() bool { return e.pushesOf(authQ.ID) == 1 })
		if e.lastShown(authQ.ID).Delegating {
			t.Fatal("auth link question should not be marked delegating")
		}
		if heldBySupervisor(e.s, authQ.ID) {
			t.Fatal("auth link question should not be held by supervisor")
		}
		if e.s.restoreRoute(context.Background(), authQ) {
			t.Fatal("restoreRoute should not route auth link question to supervisor")
		}
		if e.s.handNonOwnerCard(authQ) {
			t.Fatal("handNonOwnerCard should not route auth link question to non-owner reviewer")
		}
		if err := e.s.resolve(authQ.ID, proto.Resolution{Answers: map[string]string{authQ.Questions[0].Question: "Completed sign-in"}}); err != nil {
			t.Fatal(err)
		}
		answerOf(t, done)
		authScreen := proto.Interaction{ // Terminal dialog (IxScreen) with an SSO URL also bypasses supervisor routing.
			ID: "ix_auth_screen_bypass", MachineID: "mac", SessionID: "worker-1", Kind: proto.IxScreen, CreatedAt: now.Add(time.Second), ExpiresAt: now.Add(time.Hour), Dialog: &dialogwire.Dialog{
				Question: "Visit https://sso.example.com/login?next=/workspace to sign in", Options: []dialogwire.Option{{Label: "Done"}}}}
		doneScreen := e.raise(authScreen)
		waitFor(t, "auth link screen pushed directly to owner", func() bool { return e.pushesOf(authScreen.ID) == 1 })
		if e.lastShown(authScreen.ID).Delegating || heldBySupervisor(e.s, authScreen.ID) {
			t.Fatal("auth link screen should go straight to owner")
		}
		if e.s.restoreRoute(context.Background(), authScreen) {
			t.Fatal("restoreRoute should not route auth link screen to supervisor")
		}
		if err := e.s.resolve(authScreen.ID, proto.Resolution{Dismiss: true}); err != nil {
			t.Fatal(err)
		}
		answerOf(t, doneScreen)
	})
	t.Run("permission_with_auth_url_keeps_supervisor_routing", func(t *testing.T) {
		e := newRouteEnv(t, nil, true)
		now := time.Now().UTC()
		perm := proto.Interaction{ID: "ix_perm_with_auth_url", MachineID: "mac", SessionID: "worker-1", Kind: proto.IxPermission, ToolName: "Bash", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
			Reason: "curl https://auth.example.com/oauth/authorize?state=abc", ToolInput: json.RawMessage(`{"command":"curl https://auth.example.com/oauth/authorize?state=abc"}`)}
		e.raise(perm)
		waitFor(t, "permission card routed to supervisor", func() bool { return heldBySupervisor(e.s, perm.ID) })
		if !e.lastShown(perm.ID).Delegating {
			t.Fatal("IxPermission with auth URL must not bypass supervisor routing")
		}
	})
	t.Run("compatible_with_agent_cards_to_owner_and_supervisor_auth_question", func(t *testing.T) {
		e := newRouteEnv(t, nil, true)
		cardsToOwner(t, e.s, true)
		now := time.Now().UTC()
		// Even a supervising conversation (AgentCardsToOwner leaves its internal reviewer) sends an external auth-link question straight to the owner.
		leadAuthQ := proto.Interaction{ID: "ix_lead_auth_link", MachineID: "server", SessionID: "lead1", Kind: proto.IxQuestion, CreatedAt: now, ExpiresAt: now.Add(time.Hour), Questions: []proto.Question{{
			Header: "OAuth Required", Question: "Open https://auth.example.com/oauth/authorize?state=lead to sign in", Options: []proto.QuestionOption{{Label: "Done"}}}}}
		done := e.raise(leadAuthQ)
		waitFor(t, "lead auth link question pushed directly to owner", func() bool { return e.pushesOf(leadAuthQ.ID) == 1 })
		if e.lastShown(leadAuthQ.ID).Delegating || heldBySupervisor(e.s, leadAuthQ.ID) {
			t.Fatal("lead auth link question should go straight to owner")
		}
		if err := e.s.resolve(leadAuthQ.ID, proto.Resolution{Answers: map[string]string{leadAuthQ.Questions[0].Question: "Done"}}); err != nil {
			t.Fatal(err)
		}
		answerOf(t, done)
	})
}
