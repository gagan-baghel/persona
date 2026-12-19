Read messages (`id` from conversations_list or 8-char prefix; `turns` 2, max 10). If cut, page by `offset`.{{template "shared/mcp_language" .}}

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
    "max_bytes": {
      "type": "integer"
    },
    "offset": {
      "type": "integer"
    }
  }
}
```
