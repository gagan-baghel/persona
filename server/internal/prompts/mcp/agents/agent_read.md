{{if .Sota}}Read an Agent (agents_list); summary/final_only for results. Default 2 turns (max 10); page cuts via `offset`.{{else}}Read an agent's recent conversation (from agents_list; `turns` default 2, max 10). Keeps the newest; if cut, page by `offset`. Use `mode=final_only` or `summary` for conclusions/links.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["machine", "session_id"],
  "properties": {
    "machine": {
      "type": "string"
    },
    "session_id": {
      "type": "string",
      "description": "{{if .Sota}}ID or 8-char prefix.{{else}}full id or 8-char prefix{{end}}"
    },
    "turns": {
      "type": "integer"
    },
    "mode": {
      "type": "string",
      "enum": ["full", "summary", "final_only"]
    },
    "include_tools": {
      "type": "boolean",
      "description": "Show tool calls/errors."
    },
    "max_bytes": {
      "type": "integer"
    },
    "offset": {
      "type": "integer"
    }
  }
}
```
