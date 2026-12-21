Rank: importance/relevance/recency; topics by size; recordings newest first; local time. Project sources/freshness: kb_get/include_provenance. group=domain (topics only): domains, else top-level ancestor; headers name/count. Retention recording_text_days/minutes_days (forever by default).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["kind"],
  "properties": {
    "kind": {
      "type": "string",
      "enum": ["projects", "chats", "people", "docs", "meetings", "events", "recordings", "topics"]
    },
    "tag": {
      "type": "string"
    },
    "include_provenance": {
      "type": "boolean",
      "default": false
    },
    "include_untitled": {
      "type": "boolean",
      "description": "Include untitled; default false."
    },
    "group": {
      "type": "string",
      "enum": ["domain"]
    },
    "body_state": {
      "type": "array",
      "items": {
        "type": "string",
        "pattern": "^(complete|pending_sync|truncated|denied_permission|restricted_l4|unsupported_type|no_minutes|not_found|too_large)?$"
      },
      "description": "Docs/meetings/events; \"\"=unspecified."
    },
    "limit": {
      "type": "integer",
      "default": 30
    }
  }
}
```
