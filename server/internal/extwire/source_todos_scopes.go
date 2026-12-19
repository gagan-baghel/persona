package extwire

func init() {
	addRouteScopes(map[string]string{
		"POST /api/v1/todos/from-source":                  ScopeTodosWrite,
		"POST /api/v1/bots/feishu/todo-confirmations":     ScopeDecisionsRaise,
		"GET /api/v1/bots/feishu/todo-confirmations/{id}": ScopeDecisionsRaise,
	})
}
