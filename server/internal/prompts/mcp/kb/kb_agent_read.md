{{if eq .Lang "zh-Hans"}}按路径读取所有者发布的项目或主题工作规矩。规矩优先于任务说明，低于所有者的明确决定和授权。不确定时，先停下来询问。{{else if eq .Lang "ja"}}オーナーが公開したプロジェクトやトピックの作業ルールをパスで読みます。タスクの説明より優先し、オーナーの明示的な決定と承認に従います。判断に迷ったら作業を止めて確認してください。{{else}}Read an owner-published project or topic rule by path. The owner's working rules take precedence over the task brief and yield to the owner's explicit decisions and approvals. If unsure, stop and ask.{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["path"],
  "properties": {
    "path": {"type": "string"}
  }
}
```
