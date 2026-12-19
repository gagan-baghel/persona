Set supplied fields; "" clears text fields (clearing waiting_kind clears waiting_on); [] clears after. Use todo_complete/reopen. outward_reply records only (HTTPS source, permalink, text, RFC3339; promise overrides; due_at 24h).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {"type": "string"},
    "title": {"type": "string"},
    "notes": {"type": "string"},
    "due": {"type": "string", "description": "Date/RFC3339."},
    "remind": {"type": "string", "description": "Future time/30m/2h/1d."},
    "priority": {"type": "string", "enum": ["high", "normal", "low"]},
    "project": {"type": "string"},
    "audience": {"type": "string", "description": "human/autonomous."},
    "direction_id": {"type": "string"},
    "transfer_supervision": {"type": "boolean"},
    "conversation_id": {"type": "string", "description": "ID or self."},
    "waiting_kind": {"type": "string", "description": "owner_decision/owner_action/external."},
    "waiting_on": {"type": "string", "maxLength": 500},
    "part_of": {"type": "string", "description": "Parent ID."},
    "after": {"type": "array", "items": {"type": "string"}},
    "outward_reply": {
      "type": "object",
      "required": ["topic_url", "sent_url", "text", "sent_at"],
      "properties": {
        "topic_url": {"type": "string"},
        "sent_url": {"type": "string"},
        "text": {"type": "string"},
        "sent_at": {"type": "string"},
        "due_at": {"type": "string"},
        "promise": {"type": "boolean"}
      }
    }
  }
}
```
