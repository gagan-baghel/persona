package tray

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A task handed to a leader conversation stays in that leader's In progress tray while it runs, not only when it
// reaches user_check or a decision ask (#28499). The conversation remains its origin's tray too.
func TestInConversationCountsCurrentSupervisorInEveryState(t *testing.T) {
	running := &todo{
		Origin: "main",
		Supervision: &assistantwire.TraySupervision{
			Supervisor: "leader-1",
			State:      reviewAccepted,
		},
	}
	if !inConversation(running, "leader-1", false) {
		t.Fatal("a running task supervised by this conversation must be in its tray")
	}
	if !inConversation(running, "main", false) {
		t.Fatal("the origin conversation still owns its handed-out task")
	}
	if inConversation(running, "leader-2", false) {
		t.Fatal("a different conversation must not get the task")
	}

	// Handed from one leader to another: membership moves with the current supervisor while the origin keeps it.
	handed := &todo{
		Origin: "leader-1",
		Supervision: &assistantwire.TraySupervision{
			Supervisor: "leader-2",
			State:      reviewAccepted,
		},
	}
	if !inConversation(handed, "leader-2", false) {
		t.Fatal("the current supervisor must list the handed-over task")
	}
	if !inConversation(handed, "leader-1", false) {
		t.Fatal("the origin leader still lists its own task")
	}

	// Existing behaviour: a supervised task waiting for the owner still counts under the old review gates.
	review := &todo{
		Origin: "main",
		Supervision: &assistantwire.TraySupervision{
			Supervisor: "leader-1",
			State:      reviewUserCheck,
		},
	}
	if !inConversation(review, "leader-1", false) {
		t.Fatal("a user_check supervised task stays in the supervisor tray")
	}

	// A task with no supervisor is only in its origin's tray.
	plain := &todo{Origin: "main"}
	if !inConversation(plain, "main", false) {
		t.Fatal("the origin must list its own task")
	}
	if inConversation(plain, "leader-1", false) {
		t.Fatal("an unsupervised task must not appear in another conversation")
	}

	// The main conversation's every-task view is unchanged.
	if !inConversation(plain, "main", true) {
		t.Fatal("everyTodo keeps listing every task")
	}
}
