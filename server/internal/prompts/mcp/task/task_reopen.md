{{if eq .Lang "ja"}}依頼されたタスクを再開します。担当者や作業履歴がある場合は本人の確認が必要なことがあります。resume と text を渡すと確認後、直近に停止したエージェントを同じセッションで再開します。{{else if eq .Lang "en"}}Reopen a task at the person's request. Linked work can require confirmation. `resume` with `text` also resumes its latest stopped Agent in its session after confirmation.{{else}}按用户要求重新打开任务。已有执行记录时可能需要确认。传 resume 和 text 时，确认后在原会话恢复最近停止的 Agent。{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id"],
  "properties": {
    "id": {"type": "string"},
    "resume": {"type": "boolean"},
    "resume_why": {"type": "string"},
    "resume_session": {"type": "string"},
    "text": {"type": "string"}
  }
}
```
