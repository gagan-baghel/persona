package routes

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/db"
)

// WriteLinkError answers a link route's error: a bad input, a managed link, the to-do book unavailable, a missing
// task or link, a repository's problem, or a link the task already has.
func (c *Component) WriteLinkError(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	var inputErr taskapp.LinkInputError
	var repositoryErr repository.Problem
	switch {
	case errors.As(err, &inputErr):
		apierr.Write(w, http.StatusBadRequest, inputErr)
	case errors.Is(err, taskapp.ErrLinkManaged):
		apierr.WriteCode(w, http.StatusConflict, "task_link_managed", err)
	case errors.Is(err, c.host.TodosUnavailable()), errors.Is(err, taskapp.ErrInboxUnavailable):
		apierr.Write(w, http.StatusServiceUnavailable, c.host.TodosUnavailable())
	case errors.Is(err, db.ErrTodoNotFound):
		writeTaskNotFound(w)
	case errors.Is(err, pgx.ErrNoRows):
		apierr.WriteCode(w, http.StatusNotFound, "task_link_not_found", errors.New("task link not found"))
	case errors.As(err, &repositoryErr):
		c.host.WriteRepositoriesError(w, err)
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		apierr.WriteCode(w, http.StatusConflict, "task_link_exists", errors.New("the task already has this link"))
	case pgErr != nil && pgErr.Code == "23503":
		writeTaskNotFound(w)
	default:
		apierr.Write(w, http.StatusInternalServerError, err)
	}
}
