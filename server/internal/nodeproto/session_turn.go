package nodeproto

// EventSessionTurn is the node's session.turn: which message a conversation's turn runs, from a runtime that says so
// (headless Claude Code's command_lifecycle). {session_id, client_msg_id and once_id as the input carried them,
// joined: the running turn took it in, else the turn opens with it (with neither id: an input that had none); ended:
// the turn ended}. The manager gives a third-party message's external-data mark to the turn that runs it
// (assistant/autonomy/taint); an older manager ignores the event. queued: the runtime took the input behind its
// running turn (its send answered queued), told by the node or, with text, by the hub (devicewire.QueuedSend).
const EventSessionTurn = "session.turn"
