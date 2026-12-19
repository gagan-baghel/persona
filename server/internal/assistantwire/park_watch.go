package assistantwire

// parkWatchRoutes check or stop a parked task's command watch now (assistant park_watch_routes.go, #20473); each
// request echoes the watch's park_at (TodoWaitWatch) unchanged. The hub relays them like Routes.
var parkWatchRoutes = []string{
	"POST /api/v1/todos/{id}/watch/check",
	"POST /api/v1/todos/{id}/watch/stop",
}

func init() { Routes = append(Routes, parkWatchRoutes...) }
