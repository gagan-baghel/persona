Fork a finished turn's checkpoint into an isolated Git worktree on a new branch and start a candidate session there (`fork`), or resolve a candidate by adopting it (`adopt`) or stopping it and removing its worktree (`discard`). Only available while the workspace checkpoint rewind lab is on. Use `role` only with a live handle from the role catalog. Adopting may discard unadopted sibling candidates of the same checkpoint when `discard_siblings` is true.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["action"],
  "properties": {
    "action": {"type": "string", "enum": ["fork", "adopt", "discard"]},
    "machine_id": {"type": "string", "description": "computer id; omit for the calling computer"},
    "session_id": {"type": "string", "description": "fork: source session, default the calling session; adopt/discard: candidate session"},
    "fork_id": {"type": "string", "description": "adopt/discard: candidate record id instead of session_id"},
    "turn": {"type": "integer", "minimum": 1, "description": "fork: checkpoint turn; omit for the latest one"},
    "role": {"type": "string", "description": "fork: optional role handle such as @dev"},
    "prompt": {"type": "string", "description": "fork: optional initial instruction for the candidate"},
    "branch": {"type": "string", "description": "fork: optional new branch name"},
    "title": {"type": "string", "description": "fork: optional candidate title"},
    "parent_todo_id": {"type": "string", "description": "fork/adopt: optional to-do to link the candidate to"},
    "discard_siblings": {"type": "boolean", "description": "adopt: also stop and clean up other active candidates of the same checkpoint"}
  }
}
```
