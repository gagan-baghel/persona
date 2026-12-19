Read one knowledge base entry in full (a person, project, group chat, document, meeting, recorded meeting or topic) by the kind and id a search_knowledge result names ("kind/id" before its name). Use it right after search_knowledge when the matching lines are not enough to answer. Only reads; nothing is changed or sent.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["kind", "id"],
  "properties": {
    "kind": {
      "type": "string",
      "enum": ["projects", "chats", "people", "docs", "meetings", "events", "recordings", "topics"],
      "description": "The entry's kind, as the search result names it"
    },
    "id": {"type": "string", "description": "The entry's id, as the search result names it"}
  }
}
```
