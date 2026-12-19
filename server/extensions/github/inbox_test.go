package github

import (
	"context"
	"testing"
	"time"
)

func TestApplyNotificationsPrunesExpiredCIState(t *testing.T) {
	var inbox Inbox
	p := inbox.Poller(nil, Rules{}, InboxIO{Account: func(context.Context) string { return "me" }})

	now := time.Now().UTC()
	expiredThread := CIThread("example-org/example-repo", "old-branch")
	freshThread := CIThread("example-org/example-repo", "active-branch")

	inbox.mu.Lock()
	inbox.things = map[string]*InboxThing{
		expiredThread: {Thread: expiredThread, At: now.Add(-ForgetAfter - time.Hour)},
		freshThread:   {Thread: freshThread, At: now.Add(-time.Hour)},
	}
	inbox.marks = map[string]*readMark{
		expiredThread: {notified: now.Add(-ForgetAfter - time.Hour)},
		freshThread:   {notified: now.Add(-time.Hour)},
	}
	inbox.ci = map[string]*ciMeta{
		expiredThread: {repo: "example-org/example-repo", branch: "old-branch"},
		freshThread:   {repo: "example-org/example-repo", branch: "active-branch"},
	}
	inbox.mu.Unlock()

	p.ApplyNotifications(context.Background(), nil, true, now)

	inbox.mu.Lock()
	defer inbox.mu.Unlock()
	if _, ok := inbox.things[expiredThread]; ok {
		t.Errorf("expired CI thread still in st.things")
	}
	if _, ok := inbox.marks[expiredThread]; ok {
		t.Errorf("expired CI thread still in st.marks")
	}
	if _, ok := inbox.ci[expiredThread]; ok {
		t.Errorf("expired CI thread leaked in st.ci")
	}
	if _, ok := inbox.things[freshThread]; !ok {
		t.Errorf("fresh CI thread removed from st.things")
	}
	if _, ok := inbox.ci[freshThread]; !ok {
		t.Errorf("fresh CI thread removed from st.ci")
	}
}

// tierOf is the tier the rules give a PR / issue notification (reason) by who made the newest move, "" when they
// cannot tell (a person's ordinary comment on my PR: the model decides).
func tierOf(reason string, author User, moves []move) (tier string, why string) {
	var last *move
	if len(moves) > 0 {
		last = &moves[len(moves)-1]
	}
	return tierOfMove(reason, author, last)
}

// People's asks need me; bots' are FYI; what the rules cannot tell is the model's.
func TestTierOfPeopleAndBots(t *testing.T) {
	alice, bot := User{Login: "alice"}, User{Login: "ci-bot[bot]", Type: "Bot"}
	for _, tc := range []struct {
		reason string
		author User
		moves  []move
		tier   string
	}{
		{"review_requested", alice, nil, "action"},
		{"review_requested", User{Login: "dependabot[bot]"}, nil, "fyi"},
		{"mention", alice, []move{{who: "bob"}}, "action"},
		{"mention", alice, []move{{who: "ci-bot[bot] (bot)", bot: true}}, "fyi"},
		{"assign", bot, nil, "action"},
		{"team_mention", alice, nil, "fyi"},
		{"author", alice, []move{{who: "bob", state: "CHANGES_REQUESTED"}}, "action"},
		{"author", alice, []move{{who: "bob", state: "APPROVED"}}, "fyi"},
		{"author", alice, []move{{who: "ci-bot[bot] (bot)", bot: true}}, "fyi"},
		{"author", alice, []move{{who: "bob"}}, ""},
	} {
		if tier, _ := tierOf(tc.reason, tc.author, tc.moves); string(tier) != tc.tier {
			t.Errorf("%s %+v: %q, want %q", tc.reason, tc.moves, tier, tc.tier)
		}
	}
}
