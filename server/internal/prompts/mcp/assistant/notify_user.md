{{if .Sota}}Notify user. Owner decisions, subscribed tasks, one-time `owner_quote` requests, and P0 may ring phone. A held notice has not alerted the user.{{else}}Send a push notification (tapping opens this chat). By default only owner decisions, owner-subscribed scheduled/watch tasks, one-time owner-requested notices (with `owner_quote`), and P0 ring the phone; other notices stay silent in the App notification list. Under push grading or attention modes, non-P0 notices are held without re-pushing or adding to briefings; when held, treat the user as not alerted.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["title", "body"],
  "properties": {
    "title": {
      "type": "string"
    },
    "body": {
      "type": "string"
    },
    "push_level": {
      "type": "string",
      "enum": ["P0", "P1"],
      "description": "Omit for default (rings if subscribed/quoted; else held). P1: hold under grading. P0: urgent item needing the user now."
    },
    "owner_quote": {
      "type": "string",
      "description": "Optional: exact quote of the owner's request in this chat (e.g. 'tell me when X is ready'); verified once by the server."
    },
    "related_key": {
      "type": "string",
      "description": "Optional subject key (PR URL or to-do id) for 12h dedup and grouping under push grading."
    }
  }
}
```
