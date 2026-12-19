Permanently delete the requested Persona to-dos with one confirmation. Pass either id or ids from todo_list (up to 100 distinct IDs). Delete only at the user's request. Use todo_complete for finished work. Deletion removes notes, agent links and decisions. Agents stay as they are. Declining, replying in chat or timing out leaves all to-dos in place.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "id": {"type": "string"},
    "ids": {"type": "array", "items": {"type": "string"}, "minItems": 1}
  }
}
```
