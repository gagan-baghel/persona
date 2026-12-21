Read the recent conversation of another Persona session in A2A scope. Tool calls are counted by default; keeps the newest tail, and a cut read's first line gives the `offset` to page on. Use the exact machine_id and session_id from a2a_sessions or a quoted persona://session/<machine_id>/<session_id>. `turns` defaults to 2 (max 10). Use `mode=final_only` or `summary` for concise conclusions. Reading does not notify the session; use a2a_send to message it.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "machine_id",
    "session_id"
  ],
  "properties": {
    "machine_id": {
      "type": "string"
    },
    "session_id": {
      "type": "string"
    },
    "turns": {
      "type": "integer",
      "minimum": 1,
      "maximum": 10
    },
    "mode": {
      "type": "string",
      "enum": ["full", "summary", "final_only"]
    },
    "include_tools": {
      "type": "boolean",
      "description": "Show individual tool calls and errors."
    },
    "max_bytes": {
      "type": "integer",
      "description": "Default 9000; positive values are clamped to 256–40000 UTF-8 bytes."
    },
    "offset": {
      "type": "integer",
      "description": "Byte of the transcript a page starts at; absent, the read keeps the newest bytes."
    }
  }
}
```
