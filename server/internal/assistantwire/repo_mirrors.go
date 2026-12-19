package assistantwire

const RouteRepoMirrorSync = "POST /api/v1/assistant/repositories/{id}/mirrors/{machine_id}/sync"

const (
	RepoMirrorDefaultsPath     = "/api/v1/assistant/repositories/mirrors/defaults"
	RouteGetRepoMirrorDefaults = "GET " + RepoMirrorDefaultsPath
	RoutePutRepoMirrorDefaults = "PUT " + RepoMirrorDefaultsPath
)

// repoMirrorRoutes are the managed bare repository mirror APIs (#13197).
// All mirror routes require full credentials (no extension scopes).
var repoMirrorRoutes = []string{
	"GET /api/v1/assistant/repositories/mirrors",
	RouteGetRepoMirrorDefaults,
	RoutePutRepoMirrorDefaults,
	"GET /api/v1/assistant/repositories/{id}/mirrors/{machine_id}",
	"PUT /api/v1/assistant/repositories/{id}/mirrors/{machine_id}",
	RouteRepoMirrorSync,
	"DELETE /api/v1/assistant/repositories/{id}/mirrors/{machine_id}",
}

func init() { Routes = append(Routes, repoMirrorRoutes...) }
