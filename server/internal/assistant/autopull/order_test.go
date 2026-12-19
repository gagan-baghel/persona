package autopull

import (
	"slices"
	"strings"
	"testing"
)

func TestOrderDirectionIndices(t *testing.T) {
	hasOwner := func(i int) bool { return i == 1 || i == 3 }

	// Disabled: pure round-robin starting at cursor 2 -> [2, 3, 0, 1].
	if got := OrderDirectionIndices(4, 2, false, hasOwner); !slices.Equal(got, []int{2, 3, 0, 1}) {
		t.Fatalf("prioritize=false order = %v, want [2 3 0 1]", got)
	}

	// Enabled: owner-boosted directions lead in round-robin order [3, 1], then remaining [2, 0].
	if got := OrderDirectionIndices(4, 2, true, hasOwner); !slices.Equal(got, []int{3, 1, 2, 0}) {
		t.Fatalf("prioritize=true order = %v, want [3 1 2 0]", got)
	}
}

func TestFormatWakeTextOwnerRequestedTag(t *testing.T) {
	previews := []TodoPreview{
		NewTodoPreview("todo-a", "Owner ask", "").WithOwnerRequested(true),
		NewTodoPreview("todo-b", "Auto task", "high"),
	}
	text := FormatWakeText("Backend", previews, 0, 2, "", false)
	if !strings.Contains(text, `- [todo-a] [owner-requested] "Owner ask"`) {
		t.Fatalf("wake text missing owner-requested tag:\n%s", text)
	}
	if !strings.Contains(text, `- [todo-b] [high] "Auto task"`) {
		t.Fatalf("wake text missing high tag:\n%s", text)
	}
}
