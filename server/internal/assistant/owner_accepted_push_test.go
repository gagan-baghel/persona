package assistant

import (
	"testing"
	"time"
)

// Work the owner asked for themselves pushes its acceptance to their phone once; one an outside supervisor started in
// their name, and one the owner is to check themselves ("Please verify"), do not.
func TestOwnerAcceptedPush(t *testing.T) {
	owner := func(text string) *BriefRequest { return &BriefRequest{Text: text, At: time.Now()} }
	for _, tc := range []struct {
		name, by  string
		req       *BriefRequest
		userCheck bool
		want      int
	}{
		{"owner asked", briefByOwner, owner("修一下登录崩溃"), false, 1},
		{"outside supervision", briefByOwner, owner("<外部督办> 请汇报进度"), false, 0},
		{"assistant started", briefByAssistant, nil, false, 0},
		{"user_check", briefByOwner, owner("修一下登录崩溃"), true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, todo := newSupervisedService(t)
			s.tbriefs.mu.Lock()
			tb := s.tbriefs.briefs[s.tbriefs.links[todo.ID].Brief]
			if tb == nil {
				s.tbriefs.mu.Unlock()
				t.Fatal("the task has no brief")
			}
			tb.rec.StartedBy, tb.rec.Request = tc.by, tc.req
			s.tbriefs.mu.Unlock()
			before := len(f.pushed())
			reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "note": "PR 已合并\n第二行", "user_check": tc.userCheck})
			got := f.pushed()[before:]
			var asked []Notification
			for _, n := range got {
				if n.Asked && n.Title == todo.Title {
					asked = append(asked, n)
				}
			}
			if len(asked) != tc.want {
				t.Fatalf("pushes = %+v, want %d asked", got, tc.want)
			}
			if tc.want == 1 && (asked[0].Body != "PR 已合并" || asked[0].SessionID != "conv1") {
				t.Fatalf("push = %+v", asked[0])
			}
		})
	}
}
