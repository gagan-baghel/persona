Open a done Persona to-do again, when the user says it is not done after all. The user's own to-do is reopened at once; a task's, or one agents worked on, is confirmed on the phone first. `resume` with `text` also resumes its latest stopped Agent in its session under that one confirmation (or use task_plan `continues` for a successor).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string",
      "description": "the to-do's id (todo_…), as todo_list gives it"
    },
    "resume": {
      "type": "boolean",
      "description": "also resume its latest stopped Agent (needs text)"
    },
    "resume_why": {
      "type": "string",
      "description": "why its own context is needed (on the card)"
    },
    "resume_session": {
      "type": "string",
      "description": "optional guard: that Agent's session_id"
    },
    "text": {
      "type": "string",
      "description": "first message to the resumed Agent"
    }
  }
}
```
