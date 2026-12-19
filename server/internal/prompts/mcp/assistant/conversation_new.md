Open a requested chat; get ID and preset. Reports via conversation_send; failure or silence leaves one notice. Honor read-only refusals.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "text"
  ],
  "properties": {
    "text": {
      "type": "string",
      "description": "Self-contained first message"
    },
    "machine_id": {
      "type": "string",
      "description": "Target computer"
    },
    "tags": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "Only if asked; max 10 tags, 32 chars each"
    },
    "tier": {
      "type": "string",
      "description": "Active preset or alias; unknown/incompatible refused"
    },
    "pin": {
      "type": "boolean",
      "description": "Request direction approval after turn one"
    },
    "quote": {
      "type": "string",
      "description": "“latest”, a message ID or the owner’s exact words"
    }
  }
}
```
