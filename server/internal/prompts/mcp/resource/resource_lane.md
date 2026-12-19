Take a shared deployment or test slot as this coding Agent. Use take with the lane and a short task label in {{or .Lang "zh-Hans"}}. Preserve identifiers. Optionally bind a process you started with pid on take or claim. If bound while waiting, repeat its pid on claim. Only granted authorizes work. If queued, keep the lease_id and stop waiting actively. Do not poll or renew while queued. When Persona wakes you, claim the reservation by lease_id before it expires. Use get to check ownership, renew a grant before expires_at, release when done, or cancel a wait. Renew and release require the current lease_id and token. Stop on expiry or revocation. Keep the target's own lock for work that cannot safely overlap.

```json
{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["take", "get", "claim", "renew", "release", "cancel"]},
    "lane": {"type": "string", "maxLength": 96},
    "task": {"type": "string", "maxLength": 160},
    "pid": {"type": "integer", "minimum": 2},
    "lease_id": {"type": "string"},
    "token": {"type": "integer", "minimum": 1}
  },
  "required": ["action", "lane"],
  "additionalProperties": false
}
```
