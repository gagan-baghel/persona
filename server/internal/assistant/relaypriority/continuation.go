// A2A continuation guide for an A2A-launched child whose A2A task cannot take another message. A terminal A2A task
// stays terminal and a child does not accept a fresh unsolicited A2A task, but its underlying Agent session can still
// be continued through agent_send. The guide uses agent_send's own argument names and never invents an automatic
// protocol bridge: agent_send rechecks custody, availability and resume rules.

package relaypriority

import (
	"encoding/json"
	"strings"
)

// Terminal explains the closed task and points to the same session.
func Terminal(state, machine, session string) string {
	return "A2A task is " + strings.TrimSpace(state) + " and not waiting for an answer; nothing was sent. " +
		"A terminal A2A task cannot be reopened. " + AgentSend(machine, session)
}

// Unavailable explains why a fresh A2A task is not the route to a launched child and gives the same pointer.
func Unavailable(machine, session string) string {
	return "A2A is unavailable for a new task to this A2A-launched child. " + AgentSend(machine, session)
}

// AgentSend returns an executable agent_send example. IDs are JSON-escaped; the follow-up text is a placeholder so
// the error never copies the caller's message into another instruction context.
func AgentSend(machine, session string) string {
	args, _ := json.Marshal(map[string]string{
		"machine":    strings.TrimSpace(machine),
		"session_id": strings.TrimSpace(session),
		"text":       "FOLLOW_UP_TEXT",
	})
	return "Continue the same Agent session with agent_send using these arguments: " + string(args) +
		". Omit task for a plain follow-up; give task or todo_id only for supervised work. " +
		"If the Agent has stopped, add resume=true and a concrete resume_why; resume still requires an open task of yours, or task/todo_id as agent_send checks. " +
		"Do not pass task_id, context_id or message_id to agent_send."
}
