package extwire

// The launcher routes an extension's token may call, and the scope each needs (the scope table in
// docs/extensions/extensions.md "Permissions"). Only the list is open, through ScopeLaunchersRead's redacted selector
// view; a launcher's detail, quota, uses and health routes, the per-machine launcher routes and every write stay for
// full credentials only.
func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/launchers": ScopeLaunchersRead,
	})
}
