package todocli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hubclient"
)

const (
	tasksPath         = "/api/v1/tasks"
	personalItemsPath = "/api/v1/modules/personal-todos/items"
)

// ownerLedger reads the reconciled owner ledger for the terminal list/resolve
// path (#34745, W2-S4): Core Tasks requested with include=owner_rows and the
// personal-todos checklist items, merged by ID. A peer that does not serve the
// Tasks twin, or that answers an owner_rows request without the honoring marker
// (an N-1 peer ignoring the unknown parameter), falls back to the complete
// legacy /todos ledger. The personal-todos module is optional: its route being
// absent degrades to Tasks-only rather than failing the command.
func (o options) ownerLedger(ctx context.Context, c *hubclient.Client) ([]todo, error) {
	bounded := o.command == "ls" && !o.all
	tasks, honored, err := listOwnerTasks(ctx, c, bounded)
	if err != nil {
		if routePreHandlerAbsent(err) {
			return o.legacyTodos(ctx, c)
		}
		return nil, err
	}
	if !honored {
		return o.legacyTodos(ctx, c)
	}
	personal, err := listPersonalItems(ctx, c)
	if err != nil {
		if routePreHandlerAbsent(err) {
			personal = nil
		} else {
			return nil, err
		}
	}
	rows := ext.MergeOwnerLedger(tasks, personal)
	out := make([]todo, 0, len(rows))
	for _, row := range rows {
		out = append(out, ledgerTodo(row))
	}
	return out, nil
}

// listOwnerTasks pages the Core Tasks list with the owner_rows opt-in. bounded
// asks for open phases only, matching the old default ls payload; callers that
// need the whole ledger (--all and ID resolution) pass false. The marker is
// ANDed across pages: every page must prove the opt-in was honored.
func listOwnerTasks(ctx context.Context, c *hubclient.Client, bounded bool) ([]ext.TaskSummary, bool, error) {
	var tasks []ext.TaskSummary
	cursor := ""
	for {
		q := url.Values{}
		q.Set("include", ext.TaskIncludeOwnerRows)
		q.Set("limit", "200")
		if bounded {
			q.Set("filter", string(ext.TaskListFilterActive))
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page ext.TaskListResult
		header, _, err := c.JSONHeader(ctx, http.MethodGet, tasksPath, q, maxBytes, &page)
		if err != nil {
			return nil, false, err
		}
		// Marker presence is consistent across pages (the cursor carries the
		// owner_rows discriminator); a missing marker means an N-1 peer that
		// ignored include, so the whole set is discarded for strict fallback.
		if header.Get(ext.TaskOwnerRowsHeader) != "1" {
			return nil, false, nil
		}
		tasks = append(tasks, page.Tasks...)
		if page.NextCursor == "" {
			return tasks, true, nil
		}
		cursor = page.NextCursor
	}
}

func listPersonalItems(ctx context.Context, c *hubclient.Client) ([]ext.PersonalTodo, error) {
	var result ext.PersonalTodoListResult
	if _, err := c.JSON(ctx, http.MethodGet, personalItemsPath, nil, maxBytes, &result); err != nil {
		return nil, err
	}
	return result.Items, nil
}

// legacyTodos is the N-1 read. The bounded default ls keeps the historical
// closed_limit=1 payload bound; --all and ID resolution read the full ledger.
func (o options) legacyTodos(ctx context.Context, c *hubclient.Client) ([]todo, error) {
	var list struct {
		Todos []todo `json:"todos"`
	}
	q := url.Values{}
	if o.command == "ls" && !o.all {
		q.Set("closed_limit", "1")
	}
	if _, err := c.JSON(ctx, http.MethodGet, todosPath, q, maxBytes, &list); err != nil {
		return nil, err
	}
	if list.Todos == nil {
		return nil, hubclient.ErrResponse
	}
	return list.Todos, nil
}

// ledgerTodo maps one merged ledger row onto the terminal todo shape. Times are
// rendered as RFC3339 strings exactly like the legacy /todos JSON fields.
func ledgerTodo(row ext.OwnerLedgerRow) todo {
	doneAt, cancelledAt := "", ""
	if row.DoneAt != nil {
		doneAt = row.DoneAt.Format(time.RFC3339)
	}
	if row.CancelledAt != nil {
		cancelledAt = row.CancelledAt.Format(time.RFC3339)
	}
	t := todo{
		ID:          row.ID,
		Manager:     row.Manager,
		Title:       row.Title,
		Notes:       row.Notes,
		Project:     row.Project,
		Direction:   row.DirectionName,
		DirectionID: row.DirectionID,
		DoneAt:      doneAt,
		CancelledAt: cancelledAt,
	}
	t.View.Section = assistantwire.TodoListSection(row.Section)
	return t
}

// routePreHandlerAbsent applies the strict twin-route absence predicate to a
// hubclient error. hubclient keeps the raw body and status on HTTPError so the
// same byte-for-byte protocol rule as the web twin and the ext SDK applies.
func routePreHandlerAbsent(err error) bool {
	var httpErr *hubclient.HTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	return ext.PreHandlerRouteAbsent(httpErr.Status, httpErr.Code, "", httpErr.Body)
}

// roundsPage reads one pager of conversation rounds from the canonical
// /tasks/{id}/rounds route. An absent twin (N-1 hub or Kernel gate) falls back
// to the legacy /todos/{id}/timeline page; any other error is returned. Both
// endpoints share the {rounds,more} wire shape.
func roundsPage(ctx context.Context, c *hubclient.Client, id string, q url.Values) (assistantwire.TaskRounds, error) {
	var page assistantwire.TaskRounds
	path := tasksPath + "/" + url.PathEscape(id) + "/rounds"
	_, err := c.JSON(ctx, http.MethodGet, path, q, maxBytes, &page)
	if err == nil {
		return page, nil
	}
	if !routePreHandlerAbsent(err) {
		return assistantwire.TaskRounds{}, err
	}
	var legacy assistantwire.TodoTimeline
	legacyPath := todosPath + "/" + url.PathEscape(id) + "/timeline"
	if _, err := c.JSON(ctx, http.MethodGet, legacyPath, q, maxBytes, &legacy); err != nil {
		return assistantwire.TaskRounds{}, err
	}
	return assistantwire.TaskRounds{Rounds: legacy.Rounds, More: legacy.More}, nil
}
