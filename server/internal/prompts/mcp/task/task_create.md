{{if .Sota}}Record a task. Pass its ID as todo_id to task_plan for execution.{{else}}{{if eq .Lang "ja"}}単独のタスクを記録します。実行を依頼する場合は、返された ID を task_plan の todo_id に指定します。{{else if eq .Lang "en"}}Record one flat task. To propose execution, pass its ID in task_plan's todo_id.{{else}}记录独立任务；执行时把 ID 填入 task_plan 的 todo_id。{{end}}{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["title"],
  "properties": {
    "title": {"type": "string"},
    "notes": {"type": "string"},
    "waiting_on": {"type": "string"}
  }
}
```
