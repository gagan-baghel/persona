End this scheduled run as nothing to report (its task's condition for telling the user not met): no push or unread mark; its history keeps the summary. Only in a run's own turn outside Main chat; never for a failure, an unchecked item or the user's decision, nor with notify_user/ask_user/inbox_post.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["summary"],
  "properties": {
    "summary": {"type": "string", "maxLength": 300, "description": "one line: what was checked and found"}
  }
}
```
