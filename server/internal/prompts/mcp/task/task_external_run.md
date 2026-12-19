{{if eq .Lang "ja"}}タスクに外部実行を紐づけ、観測した状態を更新し、または解除します。link と update は run に実行元、ID、状態、観測時刻を指定します。unlink はタスクの記録を残します。{{else if eq .Lang "en"}}Link an external run, update its observed state, or unlink it from a task. Link and update require its source, run ID, status and observation timestamp in run. Unlink keeps the task.{{else}}在任务上关联、更新或解除外部运行。link 和 update 需要在 run 中提供来源、运行 ID、状态和观测时间。解除关联会保留任务。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id", "action"],
  "properties": {
    "id": {"type": "string"},
    "action": {"type": "string", "enum": ["link", "update", "unlink"]},
    "run": {
      "type": "object",
      "additionalProperties": false,
      "required": ["source", "run_id", "status", "updated_at"],
      "properties": {
        "source": {"type": "string"},
        "run_id": {"type": "string"},
        "status": {"type": "string", "enum": ["running", "waiting", "done", "failed", "cancelled"]},
        "updated_at": {"type": "string", "format": "date-time"},
        "summary": {"type": "string"},
        "url": {"type": "string"}
      }
    }
  }
}
```
