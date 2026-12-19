Import one image as private task evidence. Requires review permission. Path must be in the task workspace, artifact root or manager scratch. Returns evidence_id for task_review(needs_user) visual_evidence.screenshots.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["todo_id", "path"],
  "properties": {
    "todo_id": {"type": "string"},
    "path": {"type": "string"},
    "machine_id": {"type": "string"},
    "label": {"type": "string"}
  },
  "additionalProperties": false
}
```
