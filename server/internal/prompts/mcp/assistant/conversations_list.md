{{if .Sota}}Find chats by title/tag/last message; newest IDs first, current marked.{{else}}List chats, newest first with IDs, status and previews. Current chat marked.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "case-insensitive match on title or last message"
    },
    "tag": {
      "type": "string",
      "description": "exact tag"
    },
    "include_archived": {
      "type": "boolean",
      "description": "include marked archives"
    },
    "former_main": {
      "type": "boolean",
      "description": "Main chat only: main chats replaced by Clear context or New main chat, newest first (max 10). IDs and times only; conversation_read if needed."
    },
    "limit": {
      "type": "integer",
      "description": "default 30, max 100"
    },
    "scope": {
      "type": "string",
      "enum": [
        "own",
        "space",
        "main",
        "all"
      ]
    },
    "space": {
      "type": "string",
      "description": "slug for scope=space (default scope: own)"
    }
  }
}
```
