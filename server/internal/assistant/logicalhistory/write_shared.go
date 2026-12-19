package logicalhistory

// LogicalTransportKey marks a call that entered through the logical transport, carrying its NodeCall (or nil for a
// rebind) so root dispatch distinguishes an external transport call from an internal re-dispatch. The root aliases
// its own context key to this type so both packages share one identity.
type LogicalTransportKey struct{}

// nodeAnnouncer is the devices' word on what a computer's node announced.
type nodeAnnouncer interface {
	NodeAnnounced(id, capability string) bool
}

// codeSessionNotFound is the error code for a session the machine no longer lists.
const codeSessionNotFound = "not_found"
