package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// isolated runs the calling test again in a fresh process and reports whether this is that process. TotalAlloc is
// process-wide and other tests can leave asynchronous work alive, so allocation bounds are measured there; the parent
// returns once the child passed.
func isolated(t *testing.T) bool {
	t.Helper()
	const child = "PERSONA_TEST_ALLOCATION_CHILD"
	if os.Getenv(child) == "1" {
		return true
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), child+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("isolated allocation check: %v\n%s", err, output)
	}
	return false
}

// assistantInventory is a manager whose machine lists 8,200 sessions, 14 of them the assistant's conversations.
func assistantInventory(tb testing.TB) *Service {
	s, _, d := boxInventory()
	list := make([]proto.Session, 8200)
	for i := range list {
		list[i] = proto.Session{SessionID: fmt.Sprintf("session-%05d", i), Cwd: "/code/example", Agent: "claude",
			Status: proto.StatusDone, Title: "Example task", LastText: strings.Repeat("Example result. ", 32)}
		if i < 14 {
			list[i].Cwd = "/home/u/.persona/assistant"
		}
	}
	d.setSessions("box", list)
	if got := s.view(context.Background(), false); len(got.Conversations) != 14 {
		tb.Fatalf("conversations = %d, want 14", len(got.Conversations))
	}
	return s
}

// BenchmarkAssistantViewLargeInventory measures the complete response path:
// a small Persona list on a machine with thousands of coding conversations.
func BenchmarkAssistantViewLargeInventory(b *testing.B) {
	s := assistantInventory(b)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := json.Marshal(s.view(ctx, false)); err != nil {
			b.Fatal(err)
		}
	}
}
