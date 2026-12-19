package assistantwire

// TodoDeliverablesRoute is the task-bound read-only product fallback for a
// to-do's delivered artifacts (assistant/todo_deliverables.go, #21011). It is
// registered from its domain's own file so the central Routes literal in
// bus.go takes no new name (TestCentralListsTakeNoNewName, #12844).
const TodoDeliverablesRoute = "GET /api/v1/todos/{id}/deliverables"

func init() { Routes = append(Routes, TodoDeliverablesRoute) }
