package assistantwire

const (
	RouteMachineGitStorage = "GET /api/v1/machines/{mid}/storage/git"
	RouteMachineReclaim    = "POST /api/v1/machines/{mid}/storage/reclaim"
)

func init() { Routes = append(Routes, RouteMachineGitStorage, RouteMachineReclaim) }
