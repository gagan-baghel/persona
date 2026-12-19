package assistant

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestReuseHintsRequirePresentControllableAgent(t *testing.T) {
	for _, name := range []string{"missing", "offline", "interrupted", "view only", "live", "list error"} {
		t.Run(name, func(t *testing.T) {
			s, f := newQuietService(t)
			ctx := context.Background()
			todo, err := s.createTodo(ctx, "Retained task", "", "conv1", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.linkTodoAgent(ctx, todo.ID, "box", "old-agent", todo.Title, "/code/app", "codex"); err != nil {
				t.Fatal(err)
			}
			row := proto.Session{SessionID: "old-agent", Status: proto.StatusWorking, State: proto.StateWorking}
			switch name {
			case "missing":
				f.setSessions("box")
			case "offline":
				row.Status = proto.StatusOffline
				f.setSessions("box", row)
			case "interrupted":
				row.Status = proto.StatusInterrupted
				f.setSessions("box", row)
			case "view only":
				row.Capabilities = &proto.SessionCapabilities{Read: true}
				f.setSessions("box", row)
			default:
				f.setSessions("box", row)
			}
			if name == "list error" {
				f.mu.Lock()
				f.sessionsFail["box"] = 20
				f.mu.Unlock()
			}
			want := 0
			if name == "live" {
				want = 1
			}
			if got := s.reuseHints(ctx, "conv1", "", "/code/app", 4); len(got) != want {
				t.Fatalf("directory hint: %+v", got)
			}
			if got := s.activeReuseHints(ctx, "conv1", 4); len(got) != want {
				t.Fatalf("active hint: %+v", got)
			}
		})
	}
}
