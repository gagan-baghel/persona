package extwire

func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/tasks":                            ScopeTodosRead,
		"GET /api/v1/tasks/{id}":                       ScopeTodosRead,
		"GET /api/v1/tasks/{id}/timeline":              ScopeTodosRead,
		"GET /api/v1/tasks/{id}/rounds":                ScopeTodosRead,
		"GET /api/v1/tasks/{id}/decisions":             ScopeTodosRead,
		"POST /api/v1/tasks":                           ScopeTodosWrite,
		"PATCH /api/v1/tasks/{id}":                     ScopeTodosWrite,
		"POST /api/v1/tasks/{id}/decisions":            ScopeTodosWrite,
		"PUT /api/v1/tasks/{id}/agents/{mid}/{sid}":    ScopeTodosWrite,
		"DELETE /api/v1/tasks/{id}/agents/{mid}/{sid}": ScopeTodosWrite,
		"PUT /api/v1/tasks/{id}/external-run":          ScopeTodosWrite,
		"DELETE /api/v1/tasks/{id}/external-run":       ScopeTodosWrite,
	})
}
