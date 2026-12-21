package wire

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSyncEnumStrings(t *testing.T) {
	checkEnum(t, []ReviewState{ReviewApproved, ReviewChangesRequested, ReviewCommented, ReviewDismissed, ReviewPending}, `["APPROVED","CHANGES_REQUESTED","COMMENTED","DISMISSED","PENDING"]`)
	checkEnum(t, []CheckStatus{CheckQueued, CheckRunning, CheckCompleted, CheckWaiting, CheckRequested, CheckPending},
		`["queued","in_progress","completed","waiting","requested","pending"]`)
	checkEnum(t, []CommitState{CommitPending, CommitSuccess, CommitFailure, CommitError}, `["pending","success","failure","error"]`)
	checkEnum(t, []ThreadState{ThreadOpen, ThreadClosed, ThreadMerged}, `["open","closed","merged"]`)
	checkEnum(t, []ArchiveChatKind{ArchiveIssue, ArchivePullRequest}, `["issue","pr"]`)
	checkEnum(t, []ArchiveMessageType{ArchiveText, ArchiveSystem}, `["TEXT","SYSTEM"]`)
	checkEnum(t, []SubjectType{SubjectIssue, SubjectPullRequest, SubjectCheckSuite, SubjectRelease, SubjectDiscussion},
		`["Issue","PullRequest","CheckSuite","Release","Discussion"]`)
	checkEnum(t, []InboxKind{InboxReviewRequested, InboxMention, InboxTeamMention, InboxAssign, InboxAuthor, InboxCIFailed},
		`["review_requested","mention","team_mention","assign","author","ci_failed"]`)
}

func checkEnum[T interface {
	~string
	Valid() bool
}](t *testing.T, values []T, want string) {
	t.Helper()
	for _, v := range values {
		if !v.Valid() {
			t.Fatalf("%T rejected %q", v, v)
		}
	}
	if T("").Valid() || T("unknown").Valid() {
		t.Fatalf("%T accepts an unknown value", values[0])
	}
	if b, err := json.Marshal(values); err != nil || string(b) != want {
		t.Fatalf("encoded %s, want %s, error %v", b, want, err)
	}
	var got []T
	if err := json.Unmarshal([]byte(want), &got); err != nil || !slices.Equal(got, values) {
		t.Fatalf("decoded %v, want %v, error %v", got, values, err)
	}
}

func TestUnknownSubjectPreservesNotification(t *testing.T) {
	var n Notification
	if err := json.Unmarshal([]byte(`{"id":"8","subject":{"type":"FutureSubject"}}`), &n); err != nil {
		t.Fatal(err)
	}
	if n.ID != "8" || n.Subject.Type != "FutureSubject" || n.Subject.Type.Valid() {
		t.Fatalf("unexpected notification: %+v", n)
	}
}
