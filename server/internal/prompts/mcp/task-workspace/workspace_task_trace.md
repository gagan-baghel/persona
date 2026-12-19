{{if eq .Lang "ja"}}task_id のライフサイクルを読み、記録された原因をさかのぼります。各辺は原因と、それが参照されるタスクのイベントを結びます。truncated は深さの上限に達したことを示します。{{else if eq .Lang "en"}}Read the lifecycle of task_id and follow its recorded causes upstream. Each edge links a cause to the task event that refers to it. The truncated flag indicates that the trace reached its depth limit.{{else}}读取 task_id 的生命周期事件并沿已记录的原因向上追溯。每条边将原因连接到引用它的任务事件。truncated 表示追踪已达到深度上限。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["task_id"],
  "properties": {"task_id": {"type": "string"}}
}
```
