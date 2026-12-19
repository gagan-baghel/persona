Manage a to-do's backend workspace on explicit request. Legacy Engine creation and folder reuse still work. inspect reads saved and live state. First prepare needs operation_id, machine_id, layout and selected_repo_ids for ready repos from todo_repositories_get. Inspect unknown outcomes. Reuse the ID on retry. cancel and cleanup require the current operation_id from inspect or the prior prepare. To fix a branch/path, cancel and edit associations or naming. Unchanged successful repos and local work survive. Explicitly clean up conflicts. Cleanup removes worktrees and keeps branches by default. Use force (loses unsaved work) or delete_branch only by explicit request. After cancel or cleanup, prepare with a new operation_id. No action starts Agents or changes stages.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id", "action"],
  "properties": {
    "id": {"type": "string"},
    "action": {"type": "string", "enum": ["inspect", "prepare", "cancel", "cleanup"]},
    "operation_id": {"type": "string", "description": "Optional only for inspect."},
    "machine_id": {"type": "string"},
    "layout": {"type": "string", "enum": ["root", "container"]},
    "selected_repo_ids": {"type": "array", "items": {"type": "string"}},
    "force": {"type": "boolean"},
    "delete_branch": {"type": "boolean"}
  },
  "additionalProperties": false
}
```
