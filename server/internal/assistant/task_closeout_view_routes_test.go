//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTodoViewRoutesKeepCloseoutAndAcceptanceSeparate(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		setTodosV2Enabled(t, e.s, false)
		ctx := context.Background()
		old := time.Now().UTC().Add(-2 * time.Hour)
		for _, status := range []string{string(proto.CloseoutNotDone), string(proto.CloseoutDone)} {
			id := "closeout-" + status
			if _, err := e.s.insertTodo(ctx, db.TodoRow{ID: id, Title: "Example " + status,
				CreatedAt: old, UpdatedAt: old}); err != nil {
				t.Fatal(err)
			}
			e.f.listSession("server", status)
			e.must("PUT", "/api/v1/todos/"+id+"/agents/server/"+status, "")
			if _, _, err := e.s.updateSupervision(ctx, id, func(v *Supervision) bool {
				v.State = reviewPending
				return true
			}); err != nil {
				t.Fatal(err)
			}
		}
		e.sessions("server",
			proto.Session{SessionID: string(proto.CloseoutNotDone), State: proto.StateUnread, Status: proto.StatusIdle,
				StateSince: old, UpdatedAt: old, Work: &proto.WorkState{TurnAt: old,
					Closeout: &proto.Closeout{Status: proto.CloseoutNotDone}}},
			proto.Session{SessionID: string(proto.CloseoutDone), State: proto.StateUnread, Status: proto.StatusIdle,
				StateSince: old, UpdatedAt: old, Work: &proto.WorkState{TurnAt: old,
					Closeout: &proto.Closeout{Status: proto.CloseoutDone}}})
		read := func() map[string]listedTodo {
			t.Helper()
			var list struct {
				Todos  []listedTodo
				Counts assistantwire.TodoCounts
			}
			if err := json.Unmarshal(e.must("GET", "/api/v1/todos", "").Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			if list.Counts.Open != 2 {
				t.Fatalf("expected two open tasks: %+v", list.Counts)
			}
			rows := map[string]listedTodo{}
			for _, row := range list.Todos {
				if row.View == nil || row.DoneAt != nil || row.Supervision == nil || row.Supervision.State != reviewPending {
					t.Fatalf("a view cannot accept a task: %+v", row)
				}
				var item struct{ Todo listedTodo }
				if err := json.Unmarshal(e.must("GET", "/api/v1/todos/"+row.ID, "").Body.Bytes(), &item); err != nil {
					t.Fatal(err)
				}
				if item.Todo.View == nil || item.Todo.View.Reason != row.View.Reason {
					t.Fatalf("list and item disagree: %+v / %+v", row.View, item.Todo.View)
				}
				rows[row.ID] = row
			}
			return rows
		}
		read()
		now := time.Now().UTC()
		if _, _, err := e.s.updateSupervision(ctx, "closeout-not_done", func(v *Supervision) bool {
			v.FollowedUpAt = &now
			return true
		}); err != nil {
			t.Fatal(err)
		}
		read()
	})
}
