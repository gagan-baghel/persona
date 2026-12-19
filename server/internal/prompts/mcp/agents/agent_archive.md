Archive a coding agent's session (from agents_list) when the user asks to archive or tidy agents: it moves it to Archived in the app, deletes nothing, and agent_unarchive restores it (never remove a session otherwise). Persona also calls the agent's own archive tool where present (Codex); the result reports native: done/pending/unsupported. Without close the agent stays open on its computer. With close its agent and terminal tab are closed too (transcript kept; stopped until resumed): an agent in the caller's custody chain (its sub-agent, or the caller is its Space lead, an ancestor or main) closes directly with no phone confirmation, as does one outside it (logged) unless the caller is an unattended, guest, Inbox, side-chat, meeting or Space turn, or one that read outside content, or the agent is in a Space or on an unconfirmed computer: then the phone asks (declined: no change). A busy agent is refused: working, waiting for an answer or background work, and for close also a /loop, queued messages or a serving port. If close fails the session stays archived and open; the result says why — tell the user that, not that it closed. `force: true` cancels and closes an Agent stuck on a terminal confirmation before archiving (as `paseo archive --force`); use only when the user asks; pending permissions and plans are rejected or cancelled, never approved; busy agents, background work, subagents, queued messages, loops and serving ports stay refused; a failed close leaves it visible; force implies close and asks no second card. Not for Persona conversations (conversation_archive).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["machine", "session_id"],
  "properties": {
    "machine": {
      "type": "string",
      "description": "the machine's id or name, as agents_list shows it"
    },
    "session_id": {
      "type": "string",
      "description": "the agent's session id, or its first 8 characters"
    },
    "force": {
      "type": "boolean",
      "description": "cancel and close a confirmation-blocked Agent before archiving; only when the user asks; never approve its pending request"
    },
    "close": {
      "type": "boolean",
      "description": "close its agent on the computer (custody chain rules above); default false: archive only"
    }
  }
}
```
