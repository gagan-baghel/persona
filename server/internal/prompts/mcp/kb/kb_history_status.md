History import progress per source: state, approval, chats done / to go / paused / deferred / error / unreadable, messages read and written, deferred pages, recent calls and events. Deferred chats keep their position; counts are listed by default; `chats:true` lists every chat's read, written and deferred counts. Read-only.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "source": {
      "type": "string",
      "description": "connector id; omitted: all sources"
    },
    "chats": {
      "type": "boolean",
      "description": "list every chat's counts"
    }
  }
}
```
