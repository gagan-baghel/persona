Call a Persona tool outside the advertised core set by its exact original name with the arguments object its schema (from `persona_tools_search`) describes. The call is unpacked in the Persona MCP server and runs the same parameter checks, file/clipboard rewrites, approval cards, visibility rules, op ids and usage recording as the direct call; approvals and statistics use the original name. Call advertised core tools by their own names instead. Never invoke `persona_tools_search`, `persona_tool_call`, `work_tools_search` or `persona_call` through this tool.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "name"
  ],
  "properties": {
    "name": {
      "type": "string",
      "description": "Exact original name of a folded tool from persona_tools_search."
    },
    "arguments": {
      "type": "object",
      "description": "The original tool's arguments; an empty object is allowed."
    }
  },
  "additionalProperties": false
}
```
