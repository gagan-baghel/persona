package assistant

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistant/todohandoff"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

const personalTodoLinkKind = db.PersonalTodoLinkKind

func (p personalTodoPort) Delegate(ctx context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodoDelegation, error) {
	if err := p.load(ctx); err != nil {
		return modapi.PersonalTodoDelegation{}, err
	}
	store, ok := p.s.store().(personalTodoStore)
	if !ok {
		return modapi.PersonalTodoDelegation{}, modapi.ErrPersonalTodoUnavailable
	}
	s := p.s
	s.todos.writing.Lock()
	result, created, err := p.delegateLocked(ctx, store, id)
	s.todos.writing.Unlock()
	if created {
		s.categoryAfterTodoWrite(ctx, string(result.TaskID))
		s.todosChanged(ctx)
	}
	return result, err
}

func (p personalTodoPort) delegateLocked(ctx context.Context, store personalTodoStore, id modapi.PersonalTodoID) (result modapi.PersonalTodoDelegation, created bool, err error) {
	s := p.s
	current, ok := s.todoNow(string(id))
	if !ok {
		return modapi.PersonalTodoDelegation{}, false, modapi.ErrPersonalTodoNotFound
	}
	item, err := p.projectOne(ctx, current)
	if err != nil {
		return modapi.PersonalTodoDelegation{}, false, err
	}
	var task db.TodoRow
	if !item.ScheduleOnly {
		caller, _ := ctx.Value(toolCallerKey{}).(toolCaller)
		origin := caller.conversation
		if origin == "" {
			origin = s.settings(ctx).Main
		}
		task = s.newTaskTodoRow(ctx, "todo_"+randomHex(8), item.Title, item.Notes, origin, "", "", "", "", "")
		task.ItemType = db.ItemTypeTask
		s.setCreatedDirection(ctx, &task)
	}
	scope := todohandoff.NewDelegationScope(personalTodoLinkKind, item.ID, "")
	err = store.Transaction(ctx, func(tx pgx.Tx) error {
		var err error
		result, created, err = taskapp.DelegatePersonalTodo(ctx, tx, id, scope, &task)
		return err
	})
	if err != nil {
		return modapi.PersonalTodoDelegation{}, false, personalTodoError(err)
	}
	if created {
		s.todos.mu.Lock()
		s.addTodoRowLocked(task)
		s.todos.mu.Unlock()
	}
	return result, created, nil
}
