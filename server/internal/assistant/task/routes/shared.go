package routes

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Copies of the root's helpers the write routes share with the routes that stay there, each under its root name and
// naming the root file it copies: the root keeps its own for those routes.

// writeTaskNotFound answers 404 for a task that does not exist (task_read_detail.go).
func writeTaskNotFound(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusNotFound, assistantwire.CodeTaskNotFound, i18n.Err("assistant-task_reads.not_found"))
}

// todoErr answers a to-do write's error: 404 for a missing to-do, 409 for a completed one, 500 for any other
// (todos.go).
func todoErr(w http.ResponseWriter, err error) {
	apierr.WriteNotFoundOrConflict(w, err, db.ErrTodoNotFound, db.ErrTodoCompleted)
}
