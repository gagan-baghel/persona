{{if eq .Lang "ja"}}依頼されたタスクを完了にします。担当者が作業中の場合などは本人の確認が必要です。成果を評価するには task_review を使います。{{else if eq .Lang "en"}}Mark a task complete at the person's request. Active work and changes across conversations can require confirmation. Use task_review to judge a result against its criteria.{{else}}按用户要求将任务标为完成。涉及进行中的工作或其他会话时，可能需要确认。按验收标准评审成果请用 task_review。{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id"],
  "properties": {
    "id": {"type": "string"}
  }
}
```
