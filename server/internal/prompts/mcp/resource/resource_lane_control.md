Manage coding Agents' shared lanes from the main conversation. Read board for all lanes or one lane. Read events for one lane, using before with the oldest returned sequence for older events. Explain changes in {{or .Lang "zh-Hans"}} and confirm with the owner before acting. Preserve identifiers. Use set with lane and capacity to register or resize a lane, or remove an idle lane. Move a waiting lease_id to the front only at the owner's direction. To preempt a grant, use the exact lane, lease_id and token from a fresh board. Revocation does not terminate external work. Ensure it is safe for another Agent to start.

```json
{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["board", "events", "set", "remove", "front", "preempt"]},
    "lane": {"type": "string", "maxLength": 96},
    "capacity": {"type": "integer", "minimum": 1, "maximum": 64},
    "lease_id": {"type": "string"},
    "token": {"type": "integer", "minimum": 1},
    "before": {"type": "integer", "minimum": 1}
  },
  "required": ["action"],
  "additionalProperties": false
}
```
