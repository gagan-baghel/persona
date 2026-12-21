List the user's open to-dos, newest first: title, state and due time when set. Use it when the user asks what is on their list, what is due or what is still open, then answer in your own words. Only reads; to add, change or finish a to-do, hand it over with delegate_task.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "query": {"type": "string", "description": "Optional words a to-do's title should contain; omit for all open to-dos"}
  }
}
```
