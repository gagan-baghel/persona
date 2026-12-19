//go:build !assistant_shard || assistant_tools_prompts

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"
)

// #11584: built-in GitLab reads merge requests on gitlab.com and on the instances manager.json names, with that
// instance's token; an instance it does not name is not read.
func TestAcceptedReadsGitLabMergeRequests(t *testing.T) {
	const selfHosted = "https://gitlab.example.test/team/app/-/merge_requests/7"
	for _, tc := range []struct {
		name, pr, state     string
		configured, live    bool
		refuse, read, token string
		asks                int
	}{
		{name: "open on gitlab.com", pr: "https://gitlab.com/team/app/-/merge_requests/3", state: "open", refuse: "not merged", read: "https://gitlab.com team/app!3", asks: 1},
		{name: "merged on gitlab.com", pr: "https://gitlab.com/team/app/-/merge_requests/3", state: "merged", read: "https://gitlab.com team/app!3", asks: 1},
		{name: "merged under inherited live", pr: "https://gitlab.com/team/app/-/merge_requests/3", state: "merged", live: true, read: "https://gitlab.com team/app!3", asks: 1},
		{name: "closed on a named instance", pr: selfHosted, state: "closed", configured: true, refuse: "not merged", read: "https://gitlab.example.test team/app!7", token: "read-api-token", asks: 1},
		{name: "merged on a named instance", pr: selfHosted, state: "merged", configured: true, read: "https://gitlab.example.test team/app!7", token: "read-api-token", asks: 1},
		{name: "an instance not named", pr: selfHosted, state: "open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, todo := codeHostReviewService(t, nil, tc.pr)
			if tc.live {
				setDeliveryGate(t, s, deliveryGateLive)
			}
			gl := &fakeGitLab{state: tc.state}
			s.gitlabReview = gl.read
			if tc.configured {
				gitlabConfig(t, s, "https://gitlab.example.test", "read-api-token")
			}
			res, err := acceptReview(s, todo.ID, nil)
			if tc.refuse != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refuse) {
					t.Fatalf("accepted (%v): %s", err, res)
				}
			} else if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if len(gl.asked) != tc.asks || tc.asks > 0 && (gl.asked[0] != tc.read || gl.asked[tc.asks-1] != tc.read || gl.tokens[0] != tc.token || gl.tokens[tc.asks-1] != tc.token) {
				t.Fatalf("GitLab asked %q with %q, want %d× %q with %q", gl.asked, gl.tokens, tc.asks, tc.read, tc.token)
			}
		})
	}
}

// The status sweep polls a GitLab merge request too: once merged it wakes the supervisor its merge wait parked.
func TestPRStatusPollsGitLabMergeRequests(t *testing.T) {
	s, _, task := newSupervisedService(t)
	ctx := context.Background()
	url := "https://gitlab.com/example/app/-/merge_requests/12"
	gl := &fakeGitLab{state: "open"}
	s.gitlabReview = gl.read
	s.setTaskStage(ctx, task.ID, "review", url)
	if _, err := reviewErr(s, task.ID, mergePark(url)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.sweepPRStatuses(ctx, now)
	got := todoNow(s, task.ID)
	if got.PRStatus == nil || got.PRStatus.State != "open" || got.Supervision.State != reviewParked {
		t.Fatalf("open merge request: %+v", got.PRStatus)
	}
	gl.set("merged")
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))
	got = todoNow(s, task.ID)
	if got.DoneAt != nil || got.PRStatus.State != "merged" || got.Supervision.State != reviewPending || got.Stage != "merge" {
		t.Fatalf("merged merge request did not return to review: %+v, %+v", got.PRStatus, got.Supervision)
	}
}
