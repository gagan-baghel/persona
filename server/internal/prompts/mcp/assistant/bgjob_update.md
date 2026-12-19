Change monitoring for your job. Set shadow false to notify or enabled false to stop monitoring.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "job_id"
  ],
  "properties": {
    "job_id": {
      "type": "string"
    },
    "title": {
      "type": "string"
    },
    "todo_id": {
      "type": "string"
    },
    "poll_interval_sec": {
      "type": "integer"
    },
    "step_timeout_sec": {
      "type": "integer"
    },
    "max_rest_sec": {
      "type": "integer"
    },
    "escalate_after_sec": {
      "type": "integer"
    },
    "require_cursor_move": {
      "type": "boolean"
    },
    "shadow": {
      "type": "boolean"
    },
    "enabled": {
      "type": "boolean"
    }
  },
  "additionalProperties": false
}
```
