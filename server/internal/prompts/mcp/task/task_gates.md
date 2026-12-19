{{if eq .Lang "ja"}}タスクが始まる前に待つもの（前提）を確認・変更します。add には kind と target（先に終えるタスクの ID、PR の URL、または手動確認の識別子）が必要です。satisfy と remove には gate_id が必要です。本人が確認した手動条件だけを satisfy で解除してください。本人には「A が終わってから始めます」のように普通の言葉で伝え、gate などの用語は使いません。{{else if eq .Lang "en"}}List or change what a task waits for before it can start (its prerequisites). For add, supply kind and target (ID of the task to finish first, PR URL or manual check reference). For satisfy and remove, supply gate_id. Only a manual wait can be satisfied directly. Use satisfy when the person confirms that check. Tell the person in plain words ("starts after A is done"), never "gate".{{else}}查看或修改任务的前置条件。add 需 kind 和 target（先完成的任务 ID、PR URL 或人工检查标识）；satisfy/remove 需 gate_id。用户确认才 satisfy 人工检查。对用户说白话。{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id", "action"],
  "properties": {
    "id": {"type": "string"},
    "action": {"type": "string", "enum": ["list", "add", "satisfy", "remove"]},
    "kind": {"type": "string", "enum": ["todo_done", "pr_merged", "manual_wait"]},
    "target": {"type": "string"},
    "condition": {"type": "object"},
    "gate_id": {"type": "string"}
  }
}
```
