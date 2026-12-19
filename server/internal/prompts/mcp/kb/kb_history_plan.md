Manage history selection shared with daily ingestion. No `set`/`back_days`: refresh/list chats by group, largest first, with ids/settings. `set` applies per chat and daily; id or unique exact name; duplicates refused with ids, unknown names get close suggestions and no changes. All/own+mentions/none; `days`/`reset` per schema. `back_days` bounds history; null follows retention. More reads revoke approval and need `kb_history_resume`; fewer do not. Listing/set never starts import: show list and result, apply named exceptions, and start only after user confirms via `kb_history_resume`. Requires `kb.history.enabled`.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "source": {
      "type": "string",
      "description": "connector id from kb.history.sources; omitted: every configured source (required with set or back_days)"
    },
    "set": {
      "type": "array",
      "description": "per-chat settings to change, all or none",
      "items": {
        "type": "object",
        "required": ["chat"],
        "properties": {
          "chat": {
            "type": "string",
            "description": "the chat's id, or its exact name"
          },
          "read": {
            "type": "boolean",
            "description": "false: never read it (required unless reset)"
          },
          "store": {
            "type": "boolean",
            "description": "true: keep the whole chat; false: only the user's messages and mentions"
          },
          "days": {
            "type": ["integer", "null"],
            "description": "with store: how many days its lines are kept (null: as the rules say)"
          },
          "reset": {
            "type": "boolean",
            "description": "remove the chat's setting: the rules decide again"
          }
        }
      }
    },
    "back_days": {
      "type": ["integer", "null"],
      "description": "how many days back the import goes for this source; null: as far as the rules keep messages"
    }
  }
}
```
