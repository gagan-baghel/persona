Give the user's spoken answer to the question the conversation bound to this call asked them (a question card, or a question in its words). Put the user's answer in answer, as they said it. Approving a plan or allowing a tool is never done by voice: ask the user to tap the card on the screen instead.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["answer"],
  "properties": {
    "answer": {"type": "string", "description": "The user's answer, in their words"}
  }
}
```
