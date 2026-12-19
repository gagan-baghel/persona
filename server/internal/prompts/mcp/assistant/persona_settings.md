{{if eq .Lang "ja"}}Persona の設定を読み取り、変更します。`list` を `category` や `query` で絞り、`get` で値を読みます。依頼された変更を所有者の確認後（`autonomous` ではカードなしで監査記録）に行い、秘密情報は電話で入力します。端末の設定は `list` と `scope: "device"` で探し、選んだ `target` を `get`、`set`、`reset` に渡します。`unconfirmed` の場合は再試行前に値を読みます。まとめて変更する方法やモデル、継続的な許可の詳細は `persona-settings` スキルを参照してください。{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}读取或更改 Persona 设置。`list` 按 `category`/`query` 查找，`get` 读取。只改用户要求的设置，变更须经所有者确认（`autonomous` 下免卡审计），密钥在手机填写。设备设置用 `list` 加 `scope: "device"` 查找，选定的 `target` 传给 `get`/`set`/`reset`。遇 `unconfirmed` 先读当前值再重试。批量修改、模型和长期授权参见 `persona-settings` 技能。{{else}}Read or change Persona settings. Use `list` with `category` or `query`, then `get` a key. Change only what the owner asks for, with the owner's approval (cardless and audited under `autonomous`). Enter secrets on the phone. For device settings, use `list` with `scope: "device"` and pass a listed `target` to `get`, `set`, or `reset`. Read the current value before retrying an `unconfirmed` change. See the `persona-settings` skill for batches, models, and standing authorizations.{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "action": {
      "type": "string",
      "enum": ["list", "get", "set", "test", "add", "remove", "batch", "reset"],
      "description": "default list"
    },
    "key": {
      "type": "string",
      "description": "key from list"
    },
    "grant_scope": {
      "type": "boolean",
      "description": "{{if eq .Lang "ja"}}ガイド専用。段階計画の初回拡張切替で、この会話の同設定を24時間内に最大8回再切替する許可を申請。以降は省略。{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}仅引导模式：分阶段首次切扩展开关时，请允此对话 24h 内再切同键 ≤8 次；后续省略{{else}}Guided mode only. On first boolean extension switch in a staged plan, request up to 8 more switches of this key here within 24h. Omit later.{{end}}"
    },
    "scope": {
      "type": "string",
      "enum": ["device"],
      "description": "{{if eq .Lang "ja"}}ブラウザー/デスクトップの端末設定{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}浏览器/桌面本地设置{{else}}Browser/desktop local preferences{{end}}"
    },
    "target": {
      "type": "string",
      "description": "{{if eq .Lang "ja"}}端末一覧の対象 ID{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}设备列表目标 ID{{else}}Target ID from device list{{end}}"
    },
    "category": {
      "type": "string",
      "description": "{{if eq .Lang "ja"}}list 用カテゴリ名（省略で全検索）{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}list 分类名，省略查全类{{else}}list only: category name (omit for all){{end}}"
    },
    "query": {
      "type": "string",
      "description": "{{if eq .Lang "ja"}}list 用検索語（キー/名前/説明）{{else if or (eq .Lang "") (eq .Lang "zh-Hans")}}list 按键/名/说明搜索{{else}}list only: search key, title, or description{{end}}"
    },
    "value": {
      "type": ["string", "number", "integer", "boolean", "object", "array", "null"],
      "description": "value, provider ID, or item"
    },
    "id": {
      "type": "string",
      "description": "remove item ID"
    },
    "changes": {
      "type": "array",
      "minItems": 1,
      "items": {
        "type": "object",
        "required": ["action", "key"],
        "properties": {
          "action": {"type": "string", "enum": ["set", "add", "remove"]},
          "key": {"type": "string"},
          "value": {"type": ["string", "number", "integer", "boolean", "object", "array", "null"]},
          "id": {"type": "string"}
        },
        "additionalProperties": false
      },
      "description": "atomic batch (one card)"
    },
    "reason": {
      "type": "string"
    },
    "user_quote": {
      "type": "string",
      "description": "exact owner words; never invent"
    }
  },
  "additionalProperties": false
}
```
