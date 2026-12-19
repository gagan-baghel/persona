{{if eq .Lang "ja"}}オーナーが進み具合のカードからメインのチャットに渡した整理の会話の中だけで使います。振り分け待ちの項目（i1…）を読みます。各項目にはオーナー自身の言葉、いつどこで言ったか、自動の振り分けが決めかねた理由があり、項目を入れられる進行中のタスク（t1…）も返します。{{else if eq .Lang "en"}}Only in the conversation the owner handed a sort to from the progress card: read its items (i1…), each with the owner's own words, when and where they said them and why the automatic sorting left it, and the open tasks (t1…) an item may go to.{{else}}只在主人从进展卡片交给你整理的那段对话里用：读这批待归类的条目（i1…），每条带主人的原话、在哪说的、什么时候说的、自动归类为什么没定，以及条目可以归进去的进行中任务（t1…）。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}
```
