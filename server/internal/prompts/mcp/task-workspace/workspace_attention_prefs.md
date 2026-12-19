{{if eq .Lang "ja"}}通常のタスク通知をまとめる時間を確認します。digest_window_minutes を指定すると、変更前に本人の確認を求めます。0 はまとめない設定です。{{else if eq .Lang "en"}}Read the digest window for routine task notifications. Pass digest_window_minutes to ask the owner to approve a change. Zero turns grouping off. Read the current value first so it can be restored.{{else}}读取常规任务通知的汇总时间窗口。提供 digest_window_minutes 可请用户确认修改。设为 0 可关闭汇总。先读取当前值，以便恢复。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "digest_window_minutes": {"type": "integer", "enum": [0, 30, 60, 120]}
  }
}
```
