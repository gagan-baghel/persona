List independent Persona peer sessions in A2A scope, optionally on one machine (subagents excluded). Use the exact machine_id and session_id to message an existing session, or a2a_send with machine_id and cwd to start a subagent. By default the session list is scoped to the caller's Space when in one (ordinary chats keep all); pass scope "all" or "main" to override. Sessions are ordered round-robin across online machines (active/recent first), bounded by session_limit (default 50, max 200) and byte size; truncated replies include session_truncated and truncation_hint (pass machine_id or raise session_limit). With presets true the answer is {sessions, computers}: the computers a2a_send can start a subagent on, yours included, each with its runnable runtimes, channels and models (up to 16 per channel, with remaining count) alongside Agent preset shortcuts (tier); pass machine_id to inspect one computer. The computer catalog projects only channels whose sign-in and health checks are valid (the same failing-launcher health source); channels with expired login or failed health checks are omitted. The response includes dispatch_limit: the maximum number of your dispatched subagents that may work at once (default 3); when the cap is reached, use a2a_get to read their tasks or agents_list to see the agents, and wait for one to stop. catalog_only true returns just the computers catalog and the cap without the session list.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "machine_id": {
      "type": "string"
    },
    "presets": {
      "type": "boolean"
    },
    "scope": {
      "type": "string",
      "enum": ["space", "main", "all"],
      "description": "session list scope; default space for a Space caller and all for an ordinary conversation"
    },
    "session_limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 200,
      "description": "maximum sessions to return; default 50"
    },
    "catalog_only": {
      "type": "boolean",
      "description": "return only the computers capability catalog and dispatch_limit, with an empty sessions list"
    }
  }
}
```
