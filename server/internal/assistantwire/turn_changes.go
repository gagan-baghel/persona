package assistantwire

// The switch for the Changed files card after each Agent reply (#23287; docs/protocol/protocol.md "Changed files
// after each reply"): one per hub, off until the owner turns it on, the same on every device. The manager answers it
// (assistant/turnchanges); the hub relays it.
const (
	RouteTurnChangesGet = "GET /api/v1/agents/turn-changes/settings"
	RouteTurnChangesPut = "PUT /api/v1/agents/turn-changes/settings"
)

func init() { Routes = append(Routes, RouteTurnChangesGet, RouteTurnChangesPut) }
