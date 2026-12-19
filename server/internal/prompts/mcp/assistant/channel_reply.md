{{if eq .Lang "ja"}}後続ターンの結果を元のチャンネルメッセージに返信します。元の依頼にある channel_reply の anchor をそのまま使ってください。複数の送信先を共有する会話では必須です。再試行には同じ anchor と ref を使ってください。{{else if eq .Lang "en"}}Post a later result to the original channel message. Copy the channel_reply anchor from the original request. It is required when this conversation serves multiple destinations. Reuse the same anchor and ref on retry.{{else}}将后续轮次的结果回贴到原频道消息。请照抄原请求中 channel_reply 的 anchor。多个目标共享会话时必须提供该值。重试时请复用相同的 anchor 和 ref。{{end}} {{template "shared/visible_write_entities" .}} {{template "shared/visible_write_im" .}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["text"],
  "properties": {
    "text": {"type": "string", "minLength": 1},
    "anchor": {"type": "string", "minLength": 1},
    "ref": {"type": "string", "minLength": 1}
  }
}
```
