package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGoalVerificationFeedbackIsRoundBoundAndInvalidatesOldPass(t *testing.T) {
	s, f, task := acceptedForUserCheckOn(t, todoTestDB(t))
	ask := askOf(s, task.ID)
	post := func(conversation, round, role string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"todo_id": task.ID, "text": "Please add the missing report sources.", "asked_at": round, "verification": true})
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+conversation+"/route", strings.NewReader(string(raw)))
		if role != "" {
			r.Header.Set(RoleHeader, role)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	round := ask.AskedAt.Format(timeKeyLayout)
	before := len(sentToAgent(f))
	for _, tc := range []struct {
		conversation, round, role string
		code                      int
	}{
		{task.Origin, round, "readonly", http.StatusForbidden},
		{"other-conversation", round, "", http.StatusConflict},
		{task.Origin, ask.AskedAt.Add(-time.Second).Format(timeKeyLayout), "", http.StatusConflict},
		{task.Origin, "", "", http.StatusConflict},
	} {
		if w := post(tc.conversation, tc.round, tc.role); w.Code != tc.code {
			t.Fatalf("refusal %d: %s", w.Code, w.Body.String())
		}
	}
	if len(sentToAgent(f)) != before || todoNow(s, task.ID).Supervision.state(todoNow(s, task.ID)) != reviewUserCheck {
		t.Fatal("refused feedback consumed the verification round")
	}
	f.mu.Lock()
	f.failSend = errors.New("synthetic unavailable computer")
	f.mu.Unlock()
	if w := post(task.Origin, round, ""); w.Code != http.StatusConflict {
		t.Fatalf("failed send was hidden: %d %s", w.Code, w.Body.String())
	}
	if current := todoNow(s, task.ID); current.Supervision.state(current) != reviewUserCheck || len(sentToAgent(f)) != before {
		t.Fatal("failed feedback consumed the round or was counted sent")
	}
	f.mu.Lock()
	f.failSend = nil
	f.mu.Unlock()
	if w := post(task.Origin, round, ""); w.Code != http.StatusOK {
		t.Fatalf("feedback: %d %s", w.Code, w.Body.String())
	}
	got := todoNow(s, task.ID)
	if got.DoneAt != nil || got.Supervision.state(got) == reviewUserCheck || len(sentToAgent(f)) != before+1 || !slices.Equal(got.Supervision.DoneWhen, task.Supervision.DoneWhen) {
		t.Fatalf("feedback did not reopen/deliver safely or changed scope: %+v", got)
	}
	if result, err := s.acceptTryFromApp(context.Background(), task.ID, round); err != nil || result.taken {
		t.Fatalf("old pass closed rework: %+v %v", result, err)
	}
	if w := post(task.Origin, round, ""); w.Code != http.StatusConflict || len(sentToAgent(f)) != before+1 {
		t.Fatal("same card returned task twice")
	}
}
