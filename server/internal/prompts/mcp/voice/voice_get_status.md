Ask how the conversation bound to this call stands: whether it is working, waiting for the user or done, its current step, how long it has worked, its latest words and the cards waiting on the screen. Nothing is sent to it; the answer comes from its live state at once. Use it whenever the user asks what it is doing, how far it has got or how long it will take.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "question": {"type": "string", "description": "What the user asked about it, in a few words"}
  }
}
```
