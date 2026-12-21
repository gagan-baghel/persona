source/job_key[+tool]. Redact. shadow=mute{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "title",
    "probe_kind",
    "probe_target",
    "probe_spec"
  ],
  "properties": {
    "probe_kind": {
      "type": "string",
      "enum": [
        "builtin",
        "extension_rpc",
        "extension_read_tool"
      ]
    },
    "probe_target": {
      "type": "string"
    },
    "probe_spec": {
      "type": "object",
      "properties": {
        "source": {
          "type": "string"
        },
        "job_key": {
          "type": "string"
        },
        "tool": {
          "type": "string"
        },
        "probe_args": {
          "type": "object"
        }
      },
      "additionalProperties": false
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
