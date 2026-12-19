package ext

// MCPToolsNamespace is the mcp_tools extension point's namespace: the manager asks an extension program
// `mcp_tools.call` (a read tool), `mcp_tools.describe` (a write tool's approval-card text) and `mcp_tools.do` (an
// approved write, once per hub request_id). The call's `contribution` is the declared tool's id — the
// `contributes.mcp_tools[].id` (the tool name), not the extension id — and the params and answers are the generated
// wire types of schema/extension/mcp_tools.schema.json (docs/extensions/extensions.md "Assistant tools (`mcp_tools`,
// #13401)"). A program answers them with ext.Methods under this namespace; exttest.CheckMCPTools holds a program to
// the protocol from its own tests.
const MCPToolsNamespace = "mcp_tools"
