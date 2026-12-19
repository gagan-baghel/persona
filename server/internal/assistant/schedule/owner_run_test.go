package schedule

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

type ownerRunHost struct {
	Host
	store *memSettingsCAS
}

func (h *ownerRunHost) Store() platform.Store { return h.store }
func (h *ownerRunHost) Logf(string, ...any)   {}

func TestOwnerSubscribedAndOwnerRunConversation(t *testing.T) {
	ctx := context.Background()
	base := Task{ID: "t_owner", Title: "Morning digest", Repeat: RepeatDaily, Enabled: true, CreatedBy: "assistant",
		RunMachineID: "srv", RunSessionID: "run-1"}
	with := func(edit func(*Task)) Task { t := base; edit(&t); return t }
	tasks := []Task{
		base,
		with(func(t *Task) { t.ID, t.PageID = "t_page", "page_1" }),
		with(func(t *Task) { t.ID, t.TodoID = "t_todo", "todo_1" }),
		with(func(t *Task) { t.ID, t.WorkoutID = "t_workout", "w_1" }),
		with(func(t *Task) { t.ID, t.Internal = "t_internal", true }),
		with(func(t *Task) { t.ID, t.CreatedBy = "t_device", "device" }),
		with(func(t *Task) { t.ID, t.SessionID = "t_source", "main-1" }),
		with(func(t *Task) { t.ID, t.WakeOn = "t_wake", &TaskWakeOn{Source: "larkcli", Chat: "c1"} }),
		with(func(t *Task) { t.ID, t.InboxSource = "t_inbox", "mail" }),
		with(func(t *Task) { t.ID, t.Space = "t_space", "health" }),
		with(func(t *Task) { t.ID, t.RunMachineID = "t_anymachine", "" }),
	}
	c := New(&ownerRunHost{store: newMemSettingsCAS()})
	c.sched.Loaded, c.sched.Tasks = true, tasks
	onSrv := func(m string) bool { return m == "" || m == "srv" }

	for _, tc := range []struct {
		id, session string
		on          func(string) bool
		want        bool
	}{
		{"t_owner", "run-1", onSrv, true},
		{"t_anymachine", "run-1", onSrv, true},
		{"t_owner", "run-2", onSrv, false},                                   // another conversation
		{"t_owner", "run-1", func(string) bool { return false }, false},      // another machine
		{"t_owner", "run-1", nil, false},                                     // no machine check: fail closed
		{"missing", "run-1", onSrv, false},                                   // deleted task
		{"", "run-1", onSrv, false},                                          // no ref
		{"t_owner", "", onSrv, false},                                        // no session
		{"t_page", "run-1", onSrv, false}, {"t_todo", "run-1", onSrv, false}, // page routine, to-do follow-up
		{"t_workout", "run-1", onSrv, false}, {"t_internal", "run-1", onSrv, false},
		{"t_device", "run-1", onSrv, false}, {"t_source", "run-1", onSrv, false},
		{"t_wake", "run-1", onSrv, false}, {"t_inbox", "run-1", onSrv, false},
		{"t_space", "run-1", onSrv, false},
	} {
		got, err := c.OwnerRunConversation(ctx, tc.id, tc.session, tc.on)
		if err != nil || got != tc.want {
			t.Fatalf("%s/%s: got %v err=%v, want %v", tc.id, tc.session, got, err, tc.want)
		}
	}
	if !base.OwnerSubscribed() || tasks[1].OwnerSubscribed() || tasks[4].OwnerSubscribed() || tasks[5].OwnerSubscribed() {
		t.Fatal("OwnerSubscribed changed meaning")
	}

	// A schedule that cannot be read is an error, never a yes.
	bad := newMemSettingsCAS()
	bad.docs[TasksKey] = []byte("{not json")
	unread := New(&ownerRunHost{store: bad})
	if got, err := unread.OwnerRunConversation(ctx, "t_owner", "run-1", onSrv); got || err == nil {
		t.Fatalf("unreadable schedule: got %v err=%v, want an error", got, err)
	}
}
