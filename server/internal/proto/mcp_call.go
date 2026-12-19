package proto

// MCPCallVia describes how the originating Persona MCP connection advertised a tool call.
// The marker is optional and has no role in authorization or deduplication.
type MCPCallVia string

const (
	MCPCallViaFold       MCPCallVia = "fold"
	MCPCallViaDiscovered MCPCallVia = "discovered"
)

func (v MCPCallVia) Valid() bool { return v == MCPCallViaFold || v == MCPCallViaDiscovered }
