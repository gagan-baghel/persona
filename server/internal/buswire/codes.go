package buswire

// Error codes of the bus's own refusals (rpc.Error.Code). They travel the wire
// and are named here so neutral packages can classify a coded refusal without
// importing the bus implementation.
const (
	// CodeStaleConnection: no handshake on this connection yet, or a newer one replaced it.
	CodeStaleConnection = "stale_connection"
)
