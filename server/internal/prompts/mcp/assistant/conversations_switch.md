Preview switches. `fresh_segment` queues behind a turn. Pending decisions block it. If queued here, end this turn. Poll `batch_id` later for `outcome: "switched"` (`settled: true`, `phase: "accepted"`); report `refused` (`phase: "rejected"`) with `reason`.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "conversation_ids": {
      "type": "array",
      "items": {"type": "string"},
      "minItems": 1,
      "maxItems": 50,
      "uniqueItems": true
    },
    "machine_id": {"type": "string"},
    "target_machine_id": {"type": "string"},
    "runtime": {"type": "string"},
    "channel": {"type": "string"},
    "launcher": {"type": "string"},
    "model": {"type": "string"},
    "effort": {"type": "string"},
    "permission_mode": {"type": "string"},
    "fresh_segment": {"type": "boolean"},
    "preview": {"type": "boolean"},
    "restore_batch_id": {"type": "string"},
    "batch_id": {"type": "string"}
  }
}
```
