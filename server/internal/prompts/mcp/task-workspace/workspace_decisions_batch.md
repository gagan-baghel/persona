{{if eq .Lang "ja"}}ユーザーが選んだ回答をまとめて送信します。各項目に option または reply のどちらかを指定し、workspace_decision_groups で取得した ask_id と asked_at を expected_ask_id と expected_asked_at にそのまま渡してください。確認後に、各項目の結果と拒否理由が返ります。古くなった質問は更新し、改めてユーザーに回答を確認してください。{{else if eq .Lang "en"}}Submit answers the owner chose. Give each item exactly one option or reply. Copy ask_id and asked_at from workspace_decision_groups into expected_ask_id and expected_asked_at. After owner confirmation, the tool reports the outcome of each item. Refresh stale questions and get a new answer from the owner.{{else}}批量提交用户选定的答复。每条只填写 option 或 reply 之一，并把 workspace_decision_groups 返回的 ask_id 和 asked_at 原样传入 expected_ask_id 与 expected_asked_at。用户确认后，工具逐条返回处理结果。问题若已过期，请刷新并重新取得用户答复。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["items"],
  "properties": {
    "items": {
      "type": "array",
      "minItems": 1,
      "maxItems": 50,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["task_id", "expected_ask_id", "expected_asked_at"],
        "properties": {
          "task_id": {"type": "string"},
          "expected_ask_id": {"type": "string"},
          "expected_asked_at": {"type": "string", "format": "date-time"},
          "option": {"type": "string"},
          "reply": {"type": "string"}
        }
      }
    }
  }
}
```
