Record the owner's needs_user choice or user_check Pass ("Pass"); main chat/supervisor only. Never guess.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["todo_id", "option", "said"],
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "task id"
    },
    "option": {
      "type": "string",
      "description": "exact option label; \"\" = said is their own answer (needs quote)"
    },
    "said": {
      "type": "string",
      "description": "owner's exact words"
    },
    "quote": {
      "type": "string",
      "description": "owner message ID or exact words, verified; authorizes owner-only cancellation"
    },
    "told_agent": {
      "type": "boolean",
      "description": "true: already relayed, record only; false: relay too; both settle the ask"
    }
  }
}
```
