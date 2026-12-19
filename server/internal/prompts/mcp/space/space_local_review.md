Isolated spaces only, opt-in: get a quick independent second look at a draft you wrote for the user (a meal, training or health plan, say) from the review model, in one stateless, tool-free call. Pass the whole draft yourself; nothing else from this or any other conversation, the knowledge base or files is sent, and nothing is stored. The answer is advisory only: weigh it, never present it as approval. Only for a turn the user sent themselves.{{template "shared/mcp_language" .}}

```json
{"type":"object","required":["draft"],"properties":{"draft":{"type":"string","description":"The full draft to review, at most 32768 UTF-8 bytes."},"focus":{"type":"string","description":"Optional: what to check most closely, at most 2048 UTF-8 bytes."}},"additionalProperties":false}
```
