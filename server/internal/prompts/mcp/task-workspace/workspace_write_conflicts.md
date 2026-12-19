{{if eq .Lang "ja"}}同じリポジトリで作業中のタスクが宣言した書き込み範囲と変更ファイルの重複を確認します。task_id を指定するとそのタスクに関わる重複だけを表示します。{{else if eq .Lang "en"}}Read overlapping declared write scopes and shared changed files among open tasks in the same repository. Pass task_id to show only pairs involving that task.{{else}}查看同一仓库中未关闭任务的声明写入范围和已变更文件的重叠情况。提供 task_id 可只查看涉及该任务的冲突。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "task_id": {"type": "string"}
  }
}
```
