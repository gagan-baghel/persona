Show an expression or a gesture with your face on the user's screen, at once. Call it only when the user explicitly asks you to make a face or a gesture (to smile, to nod, to look surprised), with the choice of name closest to what they asked for. Your face already follows what you say by itself: never call it for your own replies or to go with your words. It answers at once; then answer the user in a few words as usual, while your face shows it.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "name": {
      "type": "string",
      "description": "The expression or gesture to show"
    }
  },
  "required": ["name"]
}
```
