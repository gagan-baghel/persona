What the owner said over a fixed window: their messages in Persona conversations and every reachable computer's Agent sessions, each with `source` and `why`; use it, not transcripts. `since`/`until`: dates or times, ≤31 days apart. Sources: owner_app, owner_typed (no sender found), unverified (no sender search there), persona_send (sender unproven), relay, agent (another session sent it, or `agent_prefix` regex hit), system. `unread`/`incomplete` name what was not read.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["since", "until"],
  "properties": {
    "since": {"type": "string"},
    "until": {"type": "string"},
    "machine": {"type": "string"},
    "sources": {"type": "array", "items": {"type": "string"}},
    "agent_prefix": {"type": "string"},
    "limit": {"type": "integer"},
    "cursor": {"type": "string"}
  }
}
```
