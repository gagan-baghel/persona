{{if .Sota}}Finish a supervision wake-up: silent if nothing to show, or user quietly (shown cannot become silent). After silent, output one short closing sentence restating summary, then stop; never empty (Gemini/Antigravity error; folded, not pushed).{{else}}Finish a supervision wake-up without cluttering the main chat. For visibility="silent", give a short summary; after the result, still output one short closing sentence restating it and stop. Never end on empty text (Gemini/Antigravity rejects an empty final reply as a generation error); the line is folded, not pushed, and the full turn stays in the expandable record. Use visibility="user" to show without notification; notify_user, ask_user and task_review cards promote it, and a promoted turn cannot be silent again. Only for supervision-triggered turns, not normal messages.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["visibility", "summary"],
  "properties": {
    "visibility": {"type": "string", "enum": ["silent", "user"]},
    "summary": {"type": "string", "minLength": 1, "maxLength": 1000}
  },
  "additionalProperties": false
}
```
