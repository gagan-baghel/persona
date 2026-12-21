Read by id or 8-char prefix. 2 turns (max 10). Page by offset.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string"
    },
    "turns": {
      "type": "integer"
    },
    "mode": {
      "type": "string",
      "enum": ["full", "summary", "final_only"]
    },
    "include_tools": {
      "type": "boolean"
    },
    "include_segments": {
      "type": "boolean"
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
