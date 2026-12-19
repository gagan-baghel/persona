{{if eq .Lang "ja"}}タスクの外部リンクを確認・変更します。add には link.kind と link.external_ref、update と remove には link.id が必要です。update は変更可能な属性を置き換えます。参照には reference、納品物には delivery を指定します。{{else if eq .Lang "en"}}List or change a task's external links. Add takes link.kind and link.external_ref. Update replaces the mutable attributes and remove takes only link.id. Use reference for related material, context for background and delivery for the task's own deliverable.{{else}}查看或修改任务的外部链接。add 需要 link.kind 和 link.external_ref，update 按 link.id 替换可变属性，remove 仅需 link.id。相关资料用 reference，背景用 context，任务自身的交付物用 delivery。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id", "action"],
  "properties": {
    "id": {"type": "string"},
    "action": {"type": "string", "enum": ["list", "add", "update", "remove"]},
    "link": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": {"type": "string"},
        "kind": {"type": "string"},
        "external_ref": {"type": "string"},
        "role": {"type": "string", "enum": ["delivery", "reference", "context"]},
        "delivery_state": {"type": "string"},
        "label": {"type": "string"},
        "url": {"type": "string"},
        "meta": {"type": "object"}
      }
    }
  }
}
```
