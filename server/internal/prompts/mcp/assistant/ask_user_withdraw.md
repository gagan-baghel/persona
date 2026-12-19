Withdraw this conversation's pending `ask_user` or watch approval card. Other chats' and user-owned cards are rejected; ended own cards are idempotent.{{template "shared/mcp_language" .}}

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
