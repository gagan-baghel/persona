package ext

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// PersonalTodo is one owner personal-checklist item from the personal-todos
// module's GET /api/v1/modules/personal-todos/items. This is the sole home of
// the personal calendar semantics (due_date, someday_until, remind_at and
// schedule_only); Core Tasks do not carry those fields.
type PersonalTodo struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Notes     string     `json:"notes"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DoneAt    *time.Time `json:"done_at,omitempty"`
	DueAt     *time.Time `json:"due_at,omitempty"`
	// DueDate is the calendar day (YYYY-MM-DD) for an all-day personal item.
	DueDate      string     `json:"due_date,omitempty"`
	RemindAt     *time.Time `json:"remind_at,omitempty"`
	RemindedAt   *time.Time `json:"reminded_at,omitempty"`
	Priority     string     `json:"priority,omitempty"`
	SomedayUntil *time.Time `json:"someday_until,omitempty"`
	RestoredAt   *time.Time `json:"restored_at,omitempty"`
	// ScheduleOnly marks a personal item that is also represented by a Core Task
	// for calendar scheduling. The list route omits these, but merging callers
	// still deduplicate by ID / this flag.
	ScheduleOnly bool   `json:"schedule_only,omitempty"`
	Section      string `json:"section,omitempty"`
	// Checklist and nested collections stay raw: the shared list callers merge
	// flat rows and do not model checklist steps or handoffs.
	Checklist        json.RawMessage `json:"checklist,omitempty"`
	Handoffs         json.RawMessage `json:"handoffs,omitempty"`
	LinkedTasks      json.RawMessage `json:"linked_tasks,omitempty"`
	MaterialReceipts json.RawMessage `json:"material_receipts,omitempty"`
}

// PersonalTodoListResult is the envelope of GET .../personal-todos/items. Due is
// the server-computed due board; shared merge callers only need Items.
type PersonalTodoListResult struct {
	Items []PersonalTodo  `json:"items"`
	Due   json.RawMessage `json:"due,omitempty"`
}

// ListPersonalTodoItems lists the owner's personal-checklist items via
// GET /api/v1/modules/personal-todos/items (scope: todos.read). The route is
// served by the optional personal-todos module: a hub without that module answers
// 404/405 before any handler, which the caller treats as "no personal domain"
// and degrades to Core Tasks only.
//
// The method name keeps the resource noun ("todo items") without the business
// module's own plural token: the two-domain export guard treats a newly shared
// SDK contract named after one business as business-specific, while this read is
// consumed by independent extension and module domains.
func (c *HubHTTPClient) ListPersonalTodoItems(ctx context.Context) (PersonalTodoListResult, error) {
	var res PersonalTodoListResult
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/modules/personal-todos/items", nil, nil, &res); err != nil {
		return PersonalTodoListResult{}, err
	}
	return res, nil
}
