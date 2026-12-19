List Persona to-dos (not Feishu tasks): open/failed starts by default, due first. Returns id, state, priority/project, due/remind, agents, waiting and first note line (local time). Filter by schema fields; use todo_get for details.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "status": {
      "type": "string",
      "enum": [
        "open",
        "done",
        "all"
      ],
      "description": "Default open."
    },
    "due_before": {
      "type": "string",
      "description": "Due on/before date or datetime; excludes undated."
    },
    "due_after": {
      "type": "string",
      "description": "Due on/after date or datetime; excludes undated."
    },
    "overdue": {
      "type": "boolean",
      "description": "Open and past due."
    },
    "with_agents": {
      "type": "boolean",
      "description": "true: tasks; false: user's own."
    },
    "query": {
      "type": "string",
      "description": "Match title or notes."
    },
    "project": {
      "type": "string",
      "description": "KB project slug/name."
    },
    "kind": {
      "type": "string",
      "enum": [
        "todo",
        "concern"
      ],
      "description": "todo or concern (concern_report); omitted includes both."
    },
    "conversation_id": {
      "type": "string",
      "description": "Filter by conversation ID (or self)."
    },
    "waiting_kind": {
      "type": "string",
      "enum": [
        "owner_decision",
        "owner_action",
        "external"
      ],
      "description": "Filter by waiting kind."
    },
    "limit": {
      "type": "integer",
      "description": "Default 50, max 200."
    }
  }
}
```
