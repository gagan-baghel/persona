Legacy alias of inbox_suggest `reply` (prefer inbox_suggest). Queues a ready-to-send reply draft (no blanks); put findings/omissions in `note` and optional row status moves in `changes`. Call once. {{template "shared/visible_write_entities" .}} {{template "shared/visible_write_im" .}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["text"],
  "properties": {
    "processing_turn": {
      "type": "string"
    },
    "text": {
      "type": "string"
    },
    "note": {
      "type": "string"
    },
    "changes": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["ref", "field", "value"],
        "properties": {
          "ref": {
            "type": "string"
          },
          "field": {
            "type": "string"
          },
          "value": {
            "type": "string"
          }
        }
      }
    }
  }
}
```
