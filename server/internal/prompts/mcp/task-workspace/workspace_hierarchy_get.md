{{if eq .Lang "ja"}}タスクの親と直属の子を確認します。part_of が空なら親タスクはありません。parent と child_items にはタイトルや現在のフェーズなどのタスク概要が含まれ、children には子タスクの ID が同じ順序で並びます。{{else if eq .Lang "en"}}Read a task's parent and its direct children. An empty part_of means the task has no parent. The parent and child_items fields contain task summaries with titles and current phases. The children field lists child IDs in the same order.{{else}}查看任务的父项和直接子项。part_of 为空表示该任务没有父项。parent 和 child_items 包含标题、当前阶段等任务摘要。children 按相同顺序列出子任务 ID。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["task_id"],
  "properties": {
    "task_id": {"type": "string"}
  }
}
```
