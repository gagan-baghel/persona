package wire

// AuthSource is all the source preference can store. Credentials never belong in settings.
type AuthSource struct {
	Source  string `json:"source"`
	Machine string `json:"machine,omitempty"`
}

// AccountRecord survives a restart in the connector secret. The public
// host retains its historical empty spelling.
type AccountRecord struct {
	Login     string `json:"login"`
	Host      string `json:"host,omitempty"`
	Epoch     uint64 `json:"epoch,omitempty"`
	Unsettled bool   `json:"unsettled,omitempty"`
}
