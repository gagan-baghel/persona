package extwire

// Personal-todos module reads opened to scoped extensions. The items collection
// is the checklist domain's read counterpart to Core /tasks and /todos, so it
// shares the todos.read scope (#34745, W2-S4). Mutating and module-admin routes
// stay full-credential only.

func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/modules/personal-todos/items": ScopeTodosRead,
	})
}
