//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func postAcceptVerifications(s *Service, role, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/todos/accept-verifications", strings.NewReader(body))
	if role != "" {
		r.Header.Set(RoleHeader, role)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func acceptVerificationsBody(conversation string, items ...acceptVerificationItem) string {
	raw, _ := json.Marshal(acceptVerificationsRequest{Conversation: conversation, Items: items})
	return string(raw)
}

func decodeAcceptVerifications(t *testing.T, w *httptest.ResponseRecorder) acceptVerificationsResponse {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("accept-verifications: %d %s", w.Code, w.Body.String())
	}
	var out acceptVerificationsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// userCheckInMain is a task waiting only on the owner's optional verification, in a hub whose main conversation is
// "main_chat", and the round its tray shows.
func userCheckInMain(t *testing.T) (*Service, Todo, string) {
	t.Helper()
	s, _, todo := acceptedForUserCheck(t)
	setSettings(t, s, func(v *Settings) { v.Main = "main_chat" })
	a := askOf(s, todo.ID)
	if a == nil || !a.AcceptedAt.IsZero() {
		t.Fatalf("no open verification round: %+v", a)
	}
	return s, todo, a.AskedAt.Format(timeKeyLayout)
}

func TestAcceptVerificationsAcceptsTheShownRoundOnce(t *testing.T) {
	s, todo, round := userCheckInMain(t)
	body := acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: todo.ID, AskedAt: round})

	got := decodeAcceptVerifications(t, postAcceptVerifications(s, "", body))
	if got.Accepted != 1 || len(got.Results) != 1 || got.Results[0].Result != acceptVerificationAccepted {
		t.Fatalf("the verification was not accepted: %+v", got)
	}
	if a := askOf(s, todo.ID); a == nil || a.AcceptedAt.IsZero() {
		t.Fatalf("the round is not marked accepted: %+v", a)
	}
	if now := todoNow(s, todo.ID); now.Supervision.state(now) == reviewUserCheck && now.DoneAt == nil {
		t.Fatalf("the task still waits on verification: %+v", now)
	}

	// Pressing again (a retry, a second device) takes nothing twice.
	again := decodeAcceptVerifications(t, postAcceptVerifications(s, "", body))
	if again.Accepted != 0 || again.Results[0].Result != acceptVerificationHandled {
		t.Fatalf("a repeated press was not answered handled: %+v", again)
	}
}

func TestAcceptVerificationsOnlyInTheMainConversation(t *testing.T) {
	s, todo, round := userCheckInMain(t)
	for _, conversation := range []string{"", "direction_chat"} {
		w := postAcceptVerifications(s, "", acceptVerificationsBody(conversation, acceptVerificationItem{TodoID: todo.ID, AskedAt: round}))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "not_main_conversation") {
			t.Fatalf("conversation %q: got %d %s, want 403 not_main_conversation", conversation, w.Code, w.Body.String())
		}
	}
	for _, role := range []string{"read", "watch", "answer"} {
		w := postAcceptVerifications(s, role, acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: todo.ID, AskedAt: round}))
		if w.Code != http.StatusForbidden {
			t.Fatalf("role %q: got %d, want 403", role, w.Code)
		}
	}
	if a := askOf(s, todo.ID); a == nil || !a.AcceptedAt.IsZero() {
		t.Fatalf("a refused request accepted the round: %+v", a)
	}
}

func TestAcceptVerificationsSkipsAnotherRound(t *testing.T) {
	s, todo, round := userCheckInMain(t)
	at, _ := time.Parse(timeKeyLayout, round)
	for _, shown := range []string{"", at.Add(-time.Minute).Format(timeKeyLayout)} {
		got := decodeAcceptVerifications(t, postAcceptVerifications(s, "", acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: todo.ID, AskedAt: shown})))
		if got.Skipped != 1 || got.Results[0].Code != skipRoundChanged {
			t.Fatalf("shown round %q: %+v, want skipped round_changed", shown, got)
		}
	}
	if a := askOf(s, todo.ID); a == nil || !a.AcceptedAt.IsZero() {
		t.Fatalf("a round the tray did not show was accepted: %+v", a)
	}
}

func TestAcceptVerificationsNeverAnswersADecision(t *testing.T) {
	s, f, todos := newBatchDecisionEnv(t, 1)
	td := todos[0]
	raiseDecision(t, s, f, td, todos, releaseDecision())
	setSettings(t, s, func(v *Settings) { v.Main = "main_chat" })
	a := askOf(s, td.ID)
	if a == nil || !decideAsk(a) {
		t.Fatalf("no decision raised: %+v", a)
	}
	got := decodeAcceptVerifications(t, postAcceptVerifications(s, "", acceptVerificationsBody("main_chat",
		acceptVerificationItem{TodoID: td.ID, AskedAt: a.AskedAt.Format(timeKeyLayout)})))
	if got.Accepted != 0 || got.Skipped != 1 || got.Results[0].Code != skipNotVerification {
		t.Fatalf("a decision was not skipped: %+v", got)
	}
	if after := askOf(s, td.ID); after == nil || !after.AcceptedAt.IsZero() || after.Chosen != "" {
		t.Fatalf("Accept all answered a decision: %+v", after)
	}
	if now := todoNow(s, td.ID); now.Supervision.State != reviewNeedsUser {
		t.Fatalf("the decision no longer waits on the owner: %+v", now.Supervision)
	}
}

func TestAcceptVerificationsReportsEachItem(t *testing.T) {
	s, todo, round := userCheckInMain(t)
	got := decodeAcceptVerifications(t, postAcceptVerifications(s, "", acceptVerificationsBody("main_chat",
		acceptVerificationItem{TodoID: "todo_missing"},
		acceptVerificationItem{TodoID: todo.ID, AskedAt: round})))
	if got.Failed != 1 || got.Accepted != 1 || got.Results[0].Code != "not_found" || got.Results[1].Result != acceptVerificationAccepted {
		t.Fatalf("one failed item stopped the others: %+v", got)
	}
}

func TestAcceptVerificationsValidation(t *testing.T) {
	s, todo, _ := userCheckInMain(t)
	tooMany := make([]acceptVerificationItem, maxAcceptVerificationItems+1)
	for i := range tooMany {
		tooMany[i] = acceptVerificationItem{TodoID: fmt.Sprintf("todo_%03d", i)}
	}
	for name, body := range map[string]string{
		"invalid json":   `{not-json`,
		"empty items":    acceptVerificationsBody("main_chat"),
		"too many items": acceptVerificationsBody("main_chat", tooMany...),
		"empty todo_id":  acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: "  "}),
		"duplicate":      acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: todo.ID}, acceptVerificationItem{TodoID: todo.ID}),
		"bad asked_at":   acceptVerificationsBody("main_chat", acceptVerificationItem{TodoID: todo.ID, AskedAt: "yesterday"}),
	} {
		if w := postAcceptVerifications(s, "", body); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d, want 400: %s", name, w.Code, w.Body.String())
		}
	}
}

func TestAcceptVerificationsLeavesOwnerApprovalsAlone(t *testing.T) {
	s, todo, _ := userCheckInMain(t)
	held := todoNow(s, todo.ID)
	for _, d := range []*TodoDelivery{
		{State: deliveryPR, Unblock: unblockUser, At: time.Now()},
		{State: deliveryOff, Unblock: unblockUser, At: time.Now()},
	} {
		held.Delivery = d
		if got := verificationIneligible(held); got != skipOwnerApproval {
			t.Fatalf("delivery %+v: %q, want owner_approval", d, got)
		}
	}
	held.Delivery = &TodoDelivery{State: deliveryPR, Unblock: unblockOther, At: time.Now()}
	if got := verificationIneligible(held); got != "" {
		t.Fatalf("a PR waiting on someone else is still a plain verification: %q", got)
	}
	held.Delivery, held.Supervision = nil, nil
	if got := verificationIneligible(held); got != skipNotVerification {
		t.Fatalf("an unsupervised task: %q, want not_verification", got)
	}
}
