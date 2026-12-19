package assistantwire

const (
	RouteInteractiveTurn   = "GET /api/v1/assistant/turns/{id}"
	RouteQueueInboxHandoff = "POST /api/v1/inbox/{id}/handoff/queue"
)

func init() { Routes = append(Routes, RouteInteractiveTurn) }
