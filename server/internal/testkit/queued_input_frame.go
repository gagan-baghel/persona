package testkit

// HubQueuedInputFrame is the frame the hub writes on a conversation's manager's bus connection when the node answers
// queued an app's message with no id, "Please also run the tests", sent to conversation main-sess on machine server
// (session.input_queued, assistantwire.InputQueued; hub/send.go deliverOnce). The hub's test checks the bytes it writes
// against it, and the manager's (assistant/autonomy/integration) feeds it to the call the manager's bus makes for the
// event (assistantwire.QueuedTurn), so the two ends of the way cannot drift apart.
const HubQueuedInputFrame = `{"event":"session.input_queued","params":{"machine_id":"server","session_id":"main-sess","text":"Please also run the tests"}}` + "\n"
