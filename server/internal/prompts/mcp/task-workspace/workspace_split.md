{{if eq .Lang "ja"}}ユーザーが分割を明示的に求めたときに、未完了のルートタスクを子タスクに分割します。after_indices は今回作る子タスクの位置を 0 から数えます。after には既存の兄弟タスクの ID を指定します。copy_repo_links は元のリンクを参照としてコピーし、move_blocker_ids は有効なブロッカーを子タスクに移します。{{else if eq .Lang "en"}}Split an open root task into children when the owner explicitly asks. Use zero-based after_indices for prerequisites in this batch and after for existing siblings. copy_repo_links copies the source links as references. move_blocker_ids moves active blockers from the source to that child.{{else}}在用户明确要求时，将未关闭的根任务拆成子任务。用从零开始的 after_indices 指向本批前置子任务，用 after 指定已有的同级前置任务。copy_repo_links 将源任务的链接复制为引用。move_blocker_ids 将源任务仍生效的阻塞移给该子任务。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id", "children"],
  "properties": {
    "id": {"type": "string"},
    "children": {
      "type": "array",
      "minItems": 1,
      "maxItems": 20,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["title"],
        "properties": {
          "title": {"type": "string"},
          "notes": {"type": "string"},
          "priority": {"type": "string", "enum": ["high", "normal", "low"]},
          "after_indices": {"type": "array", "items": {"type": "integer", "minimum": 0}},
          "after": {"type": "array", "items": {"type": "string"}},
          "move_blocker_ids": {"type": "array", "items": {"type": "string"}},
          "copy_repo_links": {"type": "boolean"}
        }
      }
    }
  }
}
```
