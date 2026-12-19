{{if eq .Lang "ja"}}進み具合のまとめの会話の中だけで使います。一覧にある 1 件のタスクを読みます。タスクの Agent セッションで、オーナーの最後のメッセージ以降のやり取りを予算内で読み、読み取りモデルの所見と、workspace_progress_write に渡す読み取りトークンを返します。{{else if eq .Lang "en"}}Only in a progress run's conversation: read one listed task. It reads the turns after the owner's last message in the task's Agent sessions, within the run's budget, and returns a reading model's findings and a read token to pass to workspace_progress_write.{{else}}只在进展汇总的对话里用：读清单里的一件任务。它在预算内读这件任务的 Agent 会话里主人最后一条消息之后的往来，返回读取模型的发现，以及交给 workspace_progress_write 的读取令牌。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["task"],
  "properties": {"task": {"type": "string", "description": "a task id from the run's list"}}
}
```
