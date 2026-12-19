package assistantwire

// Inbox automation document routes (#32702). The manager serves the
// assistant.inbox_automation document and the read-only audit ring through one
// manager-scoped document route; writes create a DecisionInPerson owner card
// and the Web client polls the same path with ?approval=<id>.
const (
	RouteGetInboxAutomation  = "GET /api/v1/assistant/inbox-automation"
	RoutePostInboxAutomation = "POST /api/v1/assistant/inbox-automation"
)

func init() { InboxRoutes = append(InboxRoutes, RouteGetInboxAutomation, RoutePostInboxAutomation) }
