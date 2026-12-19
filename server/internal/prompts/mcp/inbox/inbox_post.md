Post this conversation to the user's Inbox (opens it). Call only when the user explicitly asked (e.g. "tell me if worth a look", "send briefing every time") or the scheduled task enables Inbox posting—never on your own for ordinary replies or no-op runs. `title`: short row name; `summary`: 1-2 sentences on what to check; `tier`: `action` (user acts) or `fyi` (default); `reason`: authorizing request/task setting (shown on row). Re-calling soon updates the row. Does not push to phone (use notify_user).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["title", "summary", "reason"],
  "properties": {
    "title": {
      "type": "string"
    },
    "summary": {
      "type": "string"
    },
    "tier": {
      "type": "string",
      "enum": ["action", "fyi"]
    },
    "reason": {
      "type": "string"
    },
    "source_label": {
      "type": "string",
      "maxLength": 24,
      "description": "Source label (inherits task label if omitted)"
    }
  }
}
```
