package assistantwire

// RouteKBSelectionSources is GET /api/v1/kb/selection/sources: the manager advertises the connector
// sources whose older chat history the knowledge-history import can read now (K2b of #16266). The
// route is listed through init so the frozen Routes literal in bus.go takes no new name
// (server/internal/archguard central lists); the hub relays every assistantwire.Routes pattern and
// the assistant's route-parity test compares the served patterns with this slice.
const RouteKBSelectionSources = "GET /api/v1/kb/selection/sources"

func init() {
	Routes = append(Routes, RouteKBSelectionSources)
}
