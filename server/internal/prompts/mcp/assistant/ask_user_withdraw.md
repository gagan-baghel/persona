Withdraw this chat's pending `ask_user`, watch, or `message_send` card (`reason` required for `message_send`). Own chat only; ended cards idempotent.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["interaction_id"],
  "properties": {
    "interaction_id": {"type": "string"},
    "reason": {"type": "string"}
  }
}
```
