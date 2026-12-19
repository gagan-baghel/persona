{{if eq .Lang "ja"}}進み具合のまとめの会話の中だけで使います。今回のまとめを終え、次回への短いメモ（オーナーに伝えたこと、確かめたいこと）を残します。{{else if eq .Lang "en"}}Only in a progress run's conversation: end the run, leaving a short note for the next one: what you told the owner and what you are waiting to see.{{else}}只在进展汇总的对话里用：结束这次汇总，给下一次留一段简短说明：告诉了主人什么、还在等着看什么。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["note"],
  "properties": {"note": {"type": "string", "description": "at most 2,000 characters"}}
}
```
