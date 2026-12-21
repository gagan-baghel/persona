Close to-dos at the user's request. Leaders may close own agentless to-dos once the work or all children are done; note the outcome. Another conversation's to-dos and tasks with active Agents need phone confirmation (declined: no change). Concerns: concern_report. Your todo_ask_… to-do: close once answered in chat or overtaken, saying why.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string",
      "description": "the to-do's id (todo_…), as todo_list gives it"
    }
  }
}
```
