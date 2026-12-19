Track a to-do's work in another workflow system. Running or waiting counts as working. Done requests supervisor review. Failed or cancelled requests follow-up. Repeating an update is safe. Use a fresh run_id after a terminal status. Unlink keeps the to-do.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "id",
    "action"
  ],
  "properties": {
    "id": {
      "type": "string",
      "description": "To-do id from todo_list."
    },
    "action": {
      "type": "string",
      "enum": [
        "link",
        "update",
        "unlink"
      ],
      "description": "Link a new run, update it or remove its binding."
    },
    "source": {
      "type": "string",
      "description": "Stable lowercase adapter slug. Required for link and update."
    },
    "run_id": {
      "type": "string",
      "description": "Opaque runner ID. Required for link and update."
    },
    "status": {
      "type": "string",
      "enum": [
        "running",
        "waiting",
        "done",
        "failed",
        "cancelled"
      ],
      "description": "Required for link and update."
    },
    "summary": {
      "type": "string",
      "description": "One-line runner context."
    },
    "url": {
      "type": "string",
      "description": "HTTP(S) run link."
    },
    "updated_at": {
      "type": "string",
      "description": "Runner state time (RFC 3339). Required for link and update."
    }
  },
  "additionalProperties": false
}
```
