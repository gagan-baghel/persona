{
  "todo_id": {
    "type": "string",
    "description": "Optional. Persona to-do id (from task_list) this personal Agent run works for. Persona links the run to the to-do and wakes you when it replies or waits for a confirmation. \"none\" opts out of tracking."
  },
  "todo_title": {
    "type": "string",
    "description": "Optional. Title of a new to-do to open for this run when no todo_id is given. club_agent_start opens one from the session title or the first line of text when both are left out."
  }
}
