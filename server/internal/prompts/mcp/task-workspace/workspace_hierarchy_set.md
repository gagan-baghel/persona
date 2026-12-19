{{if eq .Lang "ja"}}ユーザーがタスクの移動を明示的に求めたときに使います。part_of に新しい親タスクの ID を指定します。親から外すには空文字列を指定します。前提タスクとの依存関係は保持されます。{{else if eq .Lang "en"}}Move a task in the hierarchy when the owner explicitly asks. Give the new parent ID in part_of. Use an empty string to detach the task. The task keeps its prerequisites.{{else}}在用户明确要求时移动任务。在 part_of 中填写新父项的 ID，填写空字符串可解除父子关系。任务的前置依赖会保留。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["task_id", "part_of"],
  "properties": {
    "task_id": {"type": "string"},
    "part_of": {"type": "string"}
  }
}
```
