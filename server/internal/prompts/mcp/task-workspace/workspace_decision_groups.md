{{if eq .Lang "ja"}}Task Workspace で回答待ちのタスクの質問を原因ごとに表示します。まとめて回答するときは、各項目の ask_id と asked_at をそのまま使います。{{else if eq .Lang "en"}}List the Task Workspace questions awaiting the owner's decision, grouped by cause. Copy each item's ask_id and asked_at exactly when answering in a batch.{{else}}按原因查看任务工作台中等待用户答复的问题。批量答复时，原样使用每条记录的 ask_id 和 asked_at。{{end}}{{template "shared/mcp_language" .}}

```json
{"type":"object","additionalProperties":false,"properties":{}}
```
