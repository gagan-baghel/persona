package taskapp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

type TodoClass struct {
	personal, task bool
}

func (class TodoClass) HasPersonal() bool { return class.personal }
func (class TodoClass) HasTask() bool     { return class.task }

func ClassifyTodo(row db.TodoRow, captured, execution bool) TodoClass {
	if askround.IsAskTodo(row.ID) || strings.HasPrefix(row.ID, "ask:") || row.Kind == db.KindConcern {
		return TodoClass{}
	}
	itemType := strings.TrimSpace(row.ItemType)
	task := execution || itemType == db.ItemTypeTask || row.Kind == db.ItemTypeTask || row.ExternalRun != nil ||
		row.PlanID != "" || row.Origin != "" || row.PartOf != "" || len(row.After) > 0 || row.WaitingKind != ""
	personal := !task || captured || itemType == db.ItemTypePersonal || row.DueAt != nil || row.DueDate != nil ||
		row.RemindAt != nil || row.Priority != ""
	return TodoClass{personal: personal, task: task}
}

type todoExecutionReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func PersonalTodoExecution(ctx context.Context, store platform.Store, ids []string) (map[string]bool, error) {
	if reader, ok := store.(todoExecutionReader); ok {
		return todoExecutionIDs(ctx, reader, ids)
	}
	reader, ok := store.(interface {
		ListTodoRepositories(context.Context, []string) (map[string][]repository.TaskRepository, error)
	})
	if !ok {
		return nil, nil
	}
	repos, err := reader.ListTodoRepositories(ctx, ids)
	if err != nil {
		return nil, err
	}
	work := make(map[string]bool, len(repos))
	for id, bindings := range repos {
		work[id] = len(bindings) > 0
	}
	return work, nil
}

func todoExecutionIDs(ctx context.Context, reader todoExecutionReader, ids []string) (map[string]bool, error) {
	var found []string
	err := reader.QueryRow(ctx, `SELECT ARRAY(
		SELECT todo_id FROM todo_agents WHERE todo_id = ANY($1)
		UNION SELECT todo_id FROM task_brief_todos WHERE todo_id = ANY($1)
		UNION SELECT todo_id FROM todo_supervision WHERE todo_id = ANY($1) AND (btrim(supervisor) <> '' OR done_when <> '[]')
		UNION SELECT todo_id FROM todo_repository_sets WHERE todo_id = ANY($1) AND repositories <> '[]'
		UNION SELECT task_id FROM task_links WHERE task_id = ANY($1) AND state = $2
			AND NOT (kind = $3 AND external_ref = task_id)
	)`, ids, db.TaskLinkStateConfirmed, db.PersonalTodoLinkKind).Scan(&found)
	if err != nil {
		return nil, err
	}
	work := make(map[string]bool, len(found))
	for _, id := range found {
		work[id] = true
	}
	return work, nil
}

func (class TodoClass) Project(item modapi.PersonalTodo, fields db.PersonalTodoFields) (modapi.PersonalTodo, error) {
	item.ScheduleOnly = class.task
	if len(fields.Checklist) > 0 {
		if err := json.Unmarshal(fields.Checklist, &item.Checklist); err != nil {
			return modapi.PersonalTodo{}, err
		}
	}
	if len(fields.Handoffs) > 0 {
		if err := json.Unmarshal(fields.Handoffs, &item.Handoffs); err != nil {
			return modapi.PersonalTodo{}, err
		}
	}
	item.Section = fields.Section
	var err error
	item.MaterialReceipts, err = PersonalTodoMaterials(item.Title, item.Notes, fields.MaterialReceipts)
	return item, err
}
