{{if eq .Lang "ja"}}ユーザーが明示的に求めたときに、未完了の source_id を target_id にまとめます。子タスク、リンク、ブロッカー、決定事項を移してから元のタスクを閉じます。force_with_active_agent は、元のタスクの Agent が稼働中でもまとめるようユーザーから求められたときだけ指定します。{{else if eq .Lang "en"}}Merge the open source_id into target_id when the owner explicitly asks. The target takes the children, links, blockers and decisions, and the source closes. Use force_with_active_agent only when the owner asks to proceed with an active Agent on the source.{{else}}在用户明确要求时，将未关闭的 source_id 并入 target_id。目标任务接收子任务、链接、阻塞和决定，随后关闭源任务。只有用户要求在源任务的 Agent 仍运行时继续，才设置 force_with_active_agent。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["target_id", "source_id"],
  "properties": {
    "target_id": {"type": "string"},
    "source_id": {"type": "string"},
    "force_with_active_agent": {"type": "boolean"}
  }
}
```
