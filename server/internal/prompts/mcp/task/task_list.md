{{if .Sota}}{{if eq .Lang "ja"}}タスクを更新順に一覧表示。既定は未完了。タイトルとメモを検索し、next_cursor で次へ。{{else if eq .Lang "en"}}List tasks by update time. Defaults to open tasks. Search titles and notes, or use next_cursor to continue.{{else}}按更新时间列出任务，默认显示未完成项。可搜索标题和备注，或用 next_cursor 翻页。{{end}}{{else}}{{if eq .Lang "ja"}}更新順に一覧表示（既定は未完了）。query はタイトルとメモを大文字小文字を区別せず検索し、next_cursor を cursor に渡して次へ。{{else if eq .Lang "en"}}List by latest update (open by default). query searches titles and notes case-insensitively; pass next_cursor as cursor for the next page.{{else}}按更新排序，默认未完成；query 忽略大小写搜标题/备注；next_cursor→cursor 翻页。{{end}}{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "filter": {"type": "string", "enum": ["active", "needs_you", "closed", "all"], "default": "active"},
    "query": {"type": "string"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "default": 50},
    "cursor": {"type": "string"}
  }
}
```
