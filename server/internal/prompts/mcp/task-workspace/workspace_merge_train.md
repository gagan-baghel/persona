{{if eq .Lang "ja"}}保存されたプルリクエストの情報からマージ待ちの順番を確認します。表示専用で、マージは実行しません。{{else if eq .Lang "en"}}Read the merge queue and positions from saved pull request observations. This tool only reports the queue.{{else}}根据已保存的拉取请求状态查看合并队列和排位。此工具只读取队列。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}
```
