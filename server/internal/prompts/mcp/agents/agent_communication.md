{{if eq .Lang "en"}}Use only the owner's confirmed communication grant. List your active grants, send a message, or read the newest messages since approval. Never use this for spending, deleting or approvals. A refused scope cannot be bypassed with another tool.{{else if eq .Lang "ja"}}所有者が承認した連絡許可のみ使用します。有効な許可の一覧、メッセージ送信、承認後の新着メッセージの閲覧に対応します。支払い、削除、承認には使えません。拒否された範囲を別のツールで回避しないでください。{{else}}仅使用用户已确认的沟通授权。列出自己的有效授权、发消息或读取授权后的新消息。不能用于花钱、删除或审批。范围被拒绝后不能换工具绕过。{{end}} {{template "shared/visible_write_terse" .}}

```json
{"type":"object","properties":{"action":{"type":"string","enum":["list","send","read"]},"authorization_id":{"type":"string"},"target":{"type":"string"},"text":{"type":"string"},"idempotency_key":{"type":"string"},"mentions":{"type":"array","items":{"type":"object","properties":{"user_id":{"type":"string"},"name":{"type":"string"}},"required":["user_id","name"],"additionalProperties":false}}},"required":["action"],"additionalProperties":false}
```
