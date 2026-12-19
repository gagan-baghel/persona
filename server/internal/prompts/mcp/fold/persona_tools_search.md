{{if .Sota}}Find deferred Persona tools by `query` (compact summaries; `full: true` for full schemas) or exact `names` (full schemas); omit both for group index. Call listed matches directly, else via `persona_tool_call`.{{else}}Find deferred Persona tools and their schemas. Use `query` (returns compact summaries within 8 KiB; set `full: true` for full schemas) or exact `names` (full schemas); default 5 tools, max 10. With neither, returns the group index (within 6 KiB). Stable groups: agents, tasks, todo, knowledge, conversations, schedule, inbox, mail, lark, github, imessage, files, repositories, resources, a2a, spaces, phone, health, browser, computer, machines, meeting, subscriptions, voice, places, decisions, settings, workspace, dispatch, orca, assistant, other. Call matches via `persona_tool_call`; call advertised core tools directly.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "{{if .Sota}}Search words or tool-name fragment.{{else}}Words or tool-name fragment for ranking.{{end}}"
    },
    "names": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "{{if .Sota}}Exact tool names.{{else}}Exact tool names to fetch full schemas for.{{end}}"
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 10,
      "description": "{{if .Sota}}Default 5.{{else}}Max tools; default 5, capped at 10.{{end}}"
    },
    "full": {
      "type": "boolean",
      "description": "{{if .Sota}}Full schemas.{{else}}Return full schemas (default: true for names, false for query).{{end}}"
    }
  },
  "additionalProperties": false
}
```
