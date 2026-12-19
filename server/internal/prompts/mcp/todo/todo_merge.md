Explicitly merge two open to-dos atomically. The target gains repository, PR and issue links, active blockers and decisions. Children move without cycles and prerequisites follow the target. The source closes with merged_into.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "target_id",
    "source_id"
  ],
  "properties": {
    "target_id": {
      "type": "string",
      "description": "Surviving to-do ID."
    },
    "source_id": {
      "type": "string",
      "description": "To-do ID to merge and close."
    },
    "force_with_active_agent": {
      "type": "boolean",
      "description": "Set true to merge a source with an active Agent."
    }
  },
  "additionalProperties": false
}
```
