package askround

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// ID builds the to-do id from the interaction's own: the "ix_" prefix it carries is trimmed, an id without one is used
// as it is (an older runtime's), and a short id is no panic.
func TestID(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"ix_0123456789ab", "todo_ask_0123456789ab"},
		{"legacy", "todo_ask_legacy"},
		{"ix_", "todo_ask_"},
		{"", "todo_ask_"},
	} {
		if got := ID(proto.Interaction{ID: tc.in}); got != tc.want {
			t.Errorf("ID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if !IsAskTodo("todo_ask_x") || IsAskTodo("todo_other") {
		t.Fatal("IsAskTodo does not tell a question's to-do from another")
	}
}
