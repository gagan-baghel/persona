{{if .Sota}}Change only the supplied fields of a task.{{else}}{{if eq .Lang "ja"}}タスクの指定した項目だけを変更します。{{else if eq .Lang "en"}}Change only the supplied fields of a task.{{else}}只改提供的字段。{{end}}{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id"],
  "properties": {
    "id": {"type": "string"},
    "title": {"type": "string"},
    "notes": {"type": "string"},
    "quiet": {"type": "boolean"},
    "waiting_on": {"type": "string"}
  }
}
```
