package relaypriority

import "testing"

func TestPendingInteractionAndAuthStaleFingerprint(t *testing.T) {
	for _, tc := range []struct {
		status, state string
		pending       int
		want          bool
	}{
		{status: "idle", state: "idle"},
		{status: "blocked", state: "idle", want: true},
		{status: "done", state: "needs_you", want: true},
		{status: "done", state: "idle", pending: 1, want: true},
	} {
		if got := PendingInteraction(tc.status, tc.state, tc.pending); got != tc.want {
			t.Fatalf("PendingInteraction(%q,%q,%d)=%v want %v", tc.status, tc.state, tc.pending, got, tc.want)
		}
	}
	if AuthStaleKey("", "") != "" {
		t.Fatal("an empty turn must not produce a fingerprint")
	}
	key := AuthStaleKey("turn-1", "Waiting for approval")
	stale := func(stored, end, reply string) bool {
		return AuthStaleReply(stored, "t1", end, reply)
	}
	if !stale(key, "turn-1", "Waiting for approval") {
		t.Fatal("same pre-approval reply was not recognized")
	}
	if stale(key, "turn-2", "Waiting for approval") || stale(key, "turn-1", "Done") || stale("", "turn-1", "Waiting for approval") {
		t.Fatal("different turn, reply or empty fingerprint must not be stale")
	}
	marked := "A2A t1 input_required\nWhich target?"
	if stale(AuthStaleKey("turn-1", marked), "turn-1", marked) {
		t.Fatal("an explicit marker must win over stale suppression")
	}
}
