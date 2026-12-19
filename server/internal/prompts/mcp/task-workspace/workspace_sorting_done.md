{{if eq .Lang "ja"}}片づけたことと聞いたことをオーナーに伝えたら、整理を終えます。カードに整理のボタンが戻ります。オーナーの答えを待っている項目は、あとからでも片づけられます。{{else if eq .Lang "en"}}End the sort once you have told the owner what you settled and what you asked: the card's sort button comes back. Items still waiting for the owner's answer can be settled later.{{else}}告诉主人处理了什么、问了什么之后，结束这次整理：卡片上的整理按钮会回来。还在等主人回答的条目，之后仍可以处理。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}
```
