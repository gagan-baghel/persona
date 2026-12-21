Hand routed cards to the owner only for owner-only decisions (secrets, spending, deletion, outward messages, irreversible or goal changes); otherwise use interaction_answer. Exactly one of todo_id or interaction_id. Ordinary owner decisions need recommend, prior_decision and new_context; personal action, secret and form cards are exempt. Do not ask twice.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["reason"],
  "properties": {
    "links": {
      "type": "array",
      "maxItems": 4,
      "items": {
        "type": "object",
        "required": [
          "label",
          "url"
        ],
        "properties": {
          "label": {
            "type": "string"
          },
          "url": {
            "type": "string"
          }
        }
      }
    },
    "link": {"type": "string"},
    "todo_id": {
      "type": "string"
    },
    "interaction_id": {
      "type": "string"
    },
    "reason": {
      "type": "string",
      "description": "what the user must decide and why, in their language"
    },
    "recommend": {
      "type": "string",
      "description": "recommended choice"
    },
    "prior_decision": {
      "type": "string",
      "description": "earlier owner position and date, or \"none\""
    },
    "new_context": {
      "type": "string",
      "description": "what changed or why the prior decision does not cover this"
    },
    "why_owner": {
      "type": "string",
      "enum": ["irreversible", "visible_to_others", "priority", "acceptance", "only_owner_knows"],
      "description": "with push grading, irreversible, visible_to_others and only_owner_knows push; others wait in Needs you"
    },
    "p0": {
      "type": "boolean",
      "description": "true if the user must act now; pushes even with push grading"
    }
  }
}
```
