{{if .Sota}}Routed cards only. Answer with exact text/labels, or allow/deny with reason. Owner handles secrets, outward messages, spending, irreversible actions, trust/Bypass.{{else}}Answer a routed card as supervisor/internal reviewer (including routed internal assistant cards; never your own or a non-routed assistant card). Use wake-up IDs; maintenance session_id may be empty. Prefer answer_items (not with legacy answers). Each exact question takes options: one offered label (single-choice), several (multi-select), one terminal label/number, or one free-text answer if optionless. Permissions/plans use allow and reason. Answers become task decisions. Secrets/forms, outward messages, spending, irreversible and trust/Bypass approvals need the owner (ask_escalate for tasks).{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["machine", "session_id", "interaction_id"],
  "properties": {
    "machine": {
      "type": "string",
      "description": "{{if .Sota}}From agents_list.{{else}}id/name from agents_list{{end}}"
    },
    "session_id": {
      "type": "string",
      "description": "{{if .Sota}}ID or 8-char prefix.{{else}}session id or 8-char prefix{{end}}"
    },
    "interaction_id": {
      "type": "string",
      "description": "{{if .Sota}}Card ID.{{else}}waiting id from agents_list{{end}}"
    },
    "answer_items": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["question", "options"],
        "additionalProperties": false,
        "properties": {
          "question": { "type": "string" },
          "options": {
            "type": "array",
            "minItems": 1,
            "items": { "type": "string" }
          }
        }
      }
    },
    "answers": {
      "type": "object",
      "description": "{{if .Sota}}Legacy; exclusive with answer_items.{{else}}legacy question→label(s) or free text; never with answer_items{{end}}"
    },
    "allow": {
      "type": "boolean",
      "description": "{{if .Sota}}Allow or deny permission/plan.{{else}}permission/plan: true allows, false denies{{end}}"
    },
    "reason": {
      "type": "string",
      "description": "{{if .Sota}}Saved as task decision.{{else}}why; saved as task decision{{end}}"
    }
  }
}
```
