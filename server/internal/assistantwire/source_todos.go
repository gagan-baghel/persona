package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const RouteSourceTodo = "POST /api/v1/todos/from-source"

func init() { Routes = append(Routes, RouteSourceTodo) }

// SourceTodoRequest creates an ordinary personal to-do; the authenticated caller owns the source namespace.
type SourceTodoRequest struct {
	Source    string `json:"source"`
	SourceKey string `json:"source_key"`
	Title     string `json:"title"`
	Notes     string `json:"notes,omitempty"`
}

type SourceTodoReply struct {
	TodoID  wireids.TodoID `json:"todo_id"`
	Created bool           `json:"created"`
}
