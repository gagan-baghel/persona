Approve the selected plan and start or resume, clearing a stop. Only after the user saw kb_history_plan and explicitly asked; after a stop, check kb_history_status first. `slow` is the slowest pace for two hours. `requeue_deferred` retries deferred chats from saved positions when the source read mode changes or the user asks.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["source"],
  "properties": {
    "source": {
      "type": "string",
      "description": "connector id"
    },
    "slow": {
      "type": "boolean",
      "description": "slowest pace for two hours"
    },
    "requeue_deferred": {
      "type": "boolean",
      "description": "retry deferred chats from saved positions"
    }
  }
}
```
