{{if eq .Lang "ja"}}タスクの判断履歴を確認するか、観測した結果を記録します。記録には question と choice が必要です。本人の保留中の回答には task_decided を使います。{{else if eq .Lang "en"}}Read the task's decision history or record an observed outcome with question and choice. Use task_decided for the person's answer to a pending decision.{{else}}读取任务的决策记录，或用 question 和 choice 记录已观察到的结果。用户对待处理决策的答复请用 task_decided。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id", "action"],
  "properties": {
    "id": {"type": "string"},
    "action": {"type": "string", "enum": ["list", "record"]},
    "all": {"type": "boolean", "description": "Include superseded decisions when listing."},
    "question": {"type": "string"},
    "choice": {"type": "string"},
    "reason": {"type": "string"}
  }
}
```
