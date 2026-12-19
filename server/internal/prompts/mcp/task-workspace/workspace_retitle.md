{{if eq .Lang "ja"}}古いタスクの依頼文をそのまま使った長いタイトルを整理します。dry_run を true にすると変更案を表示します。実際の変更にはユーザーの確認が必要です。手動で付けたタイトルは保持されます。{{else if eq .Lang "en"}}Shorten older task titles still copied from their original prompt. Set dry_run to true to preview proposed names. Applying the changes requires owner confirmation. Handwritten titles are preserved.{{else}}整理仍沿用原始指令长句的旧任务标题。设 dry_run 为 true 可预览建议标题。实际应用需要用户确认，手动命名的标题会保留。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {"dry_run": {"type": "boolean"}}
}
```
