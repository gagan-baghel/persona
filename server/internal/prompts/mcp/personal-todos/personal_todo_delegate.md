{{if eq .Lang "ja"}}依頼された個人のチェックリスト項目をAIタスクに関連付け、タスクIDを返します。資料の参照と確認済みの版はタスクのリンクに引き継ぎます。既存のタスクは再利用し、実行は通常の計画と承認の手順で進めます。{{else if eq .Lang "en"}}When asked to hand off a personal checklist item to AI, return the linked task ID and create the task if needed. Carry material references and recorded revisions in the task link. Use the normal planning and approval flow to start work.{{else}}用户要求把个人待办交给 AI 时，返回关联的任务 ID，需要时创建任务。资料引用及已登记的版次会随任务链接传递。执行工作仍走原有计划和审批流程。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id"],
  "properties": {
    "id": {"type": "string", "description": "The personal to-do ID."}
  }
}
```
