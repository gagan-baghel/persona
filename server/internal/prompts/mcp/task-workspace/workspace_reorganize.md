{{if eq .Lang "ja"}}確認後に複数のタスクの親または方向を変更します。part_of または direction_id を指定してください。空文字列で解除し、省略すると現在の値を維持します。include_children を指定すると子孫にも方向の変更が適用されます。transfer_supervision は担当の引き継ぎをユーザーが求めたときに使ってください。{{else if eq .Lang "en"}}Change the parent or direction of several tasks after owner confirmation. Set part_of or direction_id. An empty string clears that field and omission keeps its value. Use include_children to apply the direction change to descendants. Use transfer_supervision when the owner asks to hand supervision to the destination direction.{{else}}在用户确认后批量调整任务的父任务或方向。请指定 part_of 或 direction_id，空字符串表示清除，省略则保留原值。include_children 将方向变更应用到后代任务。仅当用户希望把督办移交给目标方向时使用 transfer_supervision。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["ids"],
  "properties": {
    "ids": {"type": "array", "items": {"type": "string"}, "minItems": 1, "maxItems": 100},
    "part_of": {"type": "string"},
    "direction_id": {"type": "string"},
    "include_children": {"type": "boolean"},
    "transfer_supervision": {"type": "boolean"}
  }
}
```
