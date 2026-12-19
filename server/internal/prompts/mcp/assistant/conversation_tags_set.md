Replace a conversation's tags; [] clears them. These user-defined labels group conversations in apps and lists. They are trimmed and de-duplicated, at most 10 of 32 characters each. Tag only conversations in your own space when the user asks for tags or grouping; never invent them. `project` puts it in a knowledge-base project its new tasks and to-dos inherit; only when the user asks. This conversation is a valid id.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string",
      "description": "full id or first 8 characters"
    },
    "tags": {
      "type": "array",
      "items": { "type": "string" },
      "description": "complete replacement list; [] clears all; omit to keep"
    },
    "project": {
      "type": "string",
      "description": "slug or name; \"\" unbinds; omit to keep"
    }
  }
}
```
