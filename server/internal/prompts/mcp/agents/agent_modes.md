Change a coding Agent's model, effort, or permission mode via `session.modes` (stopped Claude sessions save for next start; `agent_switch` changes launcher). Permission-mode changes require owner phone approval; read-only tasks, pending approvals, assistant chats, and unsupported sessions are refused.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["machine", "session_id"],
  "additionalProperties": false,
  "properties": {
    "machine": {"type": "string"},
    "session_id": {"type": "string"},
    "model": {"type": "string"},
    "effort": {"type": "string", "enum": ["auto", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"]},
    "permission_mode": {"type": "string", "enum": ["default", "acceptEdits", "plan", "auto", "bypassPermissions"]}
  }
}
```
