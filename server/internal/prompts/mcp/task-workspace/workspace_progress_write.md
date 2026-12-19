{{if eq .Lang "ja"}}進み具合のまとめの会話の中だけで使います。一覧の 1 件について判断したことを書きます。オーナーの各メッセージ（その id）への応答と種類、タスクの進み具合（要約、状態、詰まっている・待っている相手）、質問カードでオーナーに尋ねた決定です。読み取りトークンを渡してください。成り立たない書き込みは、各部分を挙げて丸ごと断られます。{{else if eq .Lang "en"}}Only in a progress run's conversation: write what you judged of one listed task: per line of the owner's (by its id) a response and its kind; the task's progress (a summary, its state, and what it is stuck on or waits for); and the decisions you put to the owner as question cards. Pass the read token. A write that does not hold is refused whole, naming each part.{{else}}只在进展汇总的对话里用：写下你对清单里一件任务的判断：主人每条消息（按它的 id）的回应及其类型；任务的进展（摘要、状态、卡在什么上或在等什么）；以及你用问题卡片交给主人的决定。把读取令牌一起传。写入不成立时整条被拒，并列出每个不成立的部分。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["task"],
  "properties": {
    "task": {"type": "string"},
    "read": {"type": "string", "description": "the read token workspace_progress_read gave for this task"},
    "responses": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["utterance", "summary", "kind"],
        "properties": {
          "utterance": {"type": "string", "description": "a line's id from the task's lines"},
          "summary": {"type": "string", "description": "what the Agent did with it, a sentence or two"},
          "kind": {"type": "string", "enum": ["waiting_on_you", "working", "answered", "no_answer", "settled"]}
        }
      }
    },
    "progress": {
      "type": "object",
      "additionalProperties": false,
      "required": ["summary", "state"],
      "properties": {
        "summary": {"type": "string"},
        "state": {"type": "string", "enum": ["working", "waiting_on_you", "done_for_review", "stuck"]},
        "on": {"type": "string", "description": "what it is stuck on or waits for; required when stuck"}
      }
    },
    "decisions": {
      "type": "array",
      "maxItems": 3,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["question", "options"],
        "properties": {
          "question": {"type": "string"},
          "options": {"type": "array", "minItems": 2, "maxItems": 4, "items": {"type": "string"}}
        }
      }
    }
  }
}
```
