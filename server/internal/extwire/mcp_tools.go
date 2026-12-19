package extwire

// The mcp_tools extension point's protocol calls (schema/extension/mcp_tools.schema.json;
// docs/extensions/extensions.md "Assistant tools (`mcp_tools`, #13401)"). The extension manager asks an extension
// program to run one of the tools its manifest declares in contributes.mcp_tools: the call's contribution is the
// tool's id (the manifest item's id), not the extension id.
const (
	// MCPToolsCallMethod is mcp_tools.call: a read tool runs with the model's arguments and answers
	// wire.MCPToolCallResult (text, optional images and views).
	MCPToolsCallMethod = "mcp_tools.call"
	// MCPToolsDescribeMethod is mcp_tools.describe: a write tool's card text
	// (wire.MCPToolDescribeResult.Summary) before the owner approves the write.
	MCPToolsDescribeMethod = "mcp_tools.describe"
	// MCPToolsDoMethod is mcp_tools.do: the approved write, run once per wire.MCPToolRequestID after the
	// owner's card; the hub never resends it and never retries a call.
	MCPToolsDoMethod = "mcp_tools.do"
)
