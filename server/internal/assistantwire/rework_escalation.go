package assistantwire

// Rework escalation is the manager-scoped JSON document for the opt-in rework ladder (#31963). It is a domain file
// appended through init so the central Routes literal in bus.go takes no new names (CentralListsTakeNoNewName).
const (
	ReworkEscalationRoute    = "/api/v1/assistant/rework-escalation"
	RouteReworkEscalationGet = "GET " + ReworkEscalationRoute
	RouteReworkEscalationPut = "PUT " + ReworkEscalationRoute
)

func init() {
	Routes = append(Routes, RouteReworkEscalationGet, RouteReworkEscalationPut)
}
