{{if eq .Lang "ja"}}整理の項目を片づけます。各項目に、オーナーの言語で一行の理由を付けます。自分で判断してよいもの：not_task、attach（task は t… か new:<項目>）、keep（以前自動で作られたタスク）。この会話の ask_user カードにオーナーが答えたときだけ、question にその質問をそのまま入れて：create（title、with でほかの項目も同じタスクへ）と close。asked はオーナーに聞いた項目の印です。結果は項目ごとに返り、オーナーはカードから元に戻せます。{{else if eq .Lang "en"}}Settle items of the sort, each with a one-line reason in the owner's language. On your own: not_task, attach (task t… or new:<item>), keep (a task opened earlier). Only on the owner's answer to an ask_user card in this conversation, with question set to that exact question: create (title; with puts other items into it) and close. asked marks the items you put to the owner. Each item answers on its own line; the owner can undo any from the card.{{else}}处理这批里的条目，每条写一句理由（用主人的语言）。可以自己定的：not_task、attach（task 填 t… 或 new:<条目>）、keep（以前自动建的任务）。只有主人在这段对话的 ask_user 卡上答过才能做的（question 填你问的那句原话）：create（title；with 把别的条目并进这件任务）和 close。asked 标记你已经问了主人的条目。每条单独返回结果；主人可以在卡片上撤销。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["items"],
  "properties": {
    "items": {
      "type": "array",
      "minItems": 1,
      "maxItems": 30,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["item", "do"],
        "properties": {
          "item": {"type": "string"},
          "do": {"type": "string", "enum": ["attach", "not_task", "keep", "create", "close", "asked"]},
          "task": {"type": "string"},
          "title": {"type": "string"},
          "with": {"type": "array", "items": {"type": "string"}},
          "question": {"type": "string"},
          "why": {"type": "string", "maxLength": 300}
        }
      }
    }
  }
}
```
