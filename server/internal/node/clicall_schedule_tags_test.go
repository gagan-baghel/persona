package node

import "testing"

func TestScheduleCLIAllowlist(t *testing.T) {
	n := newTestNode(t)
	cwd := n.assistantDirOf(".persona/assistant")
	for _, name := range []string{"schedule_routine", "schedule_followup"} {
		if !n.mayCall(cwd, name) {
			t.Fatalf("%s unavailable to verified assistant", name)
		}
	}
	for _, name := range []string{"schedule_delete", "schedule_routine_extra", "phone_contacts", "example_list"} {
		if n.mayCall(cwd, name) {
			t.Fatalf("unexpected tool allowed: %s", name)
		}
	}
}
