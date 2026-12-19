package relaypriority

import (
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/callerror"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	A2AQueued             = "queued"
	A2ASending            = "sending"
	A2ADelivered          = "delivered"
	A2AUncertain          = "uncertain"
	NodeBusyWaitingReason = "The node could not accept the request; waiting for a live, idle session."
)

// A2AParams selects the idle-only node method for an ordinary task or a
// system notice. Older nodes need a separate call to resume a stopped Agent.
func A2AParams(session, text, id string, source *proto.MessageSource, resume, wakeOnSend bool) (string, map[string]any) {
	params := map[string]any{
		"session_id": session, "text": text, "client_msg_id": id, "message_source": source,
	}
	if resume {
		if !wakeOnSend {
			return "session.a2a.wake", params
		}
		params["a2a_wake_on_send"] = true
	}
	return "session.a2a.send", params
}

// A2AReply is the node's response to a send or wake.
type A2AReply struct {
	queued  bool
	started string
}

// UnmarshalJSON keeps only the evidence needed to check a node's reply.
// A session returned with a start error did not acknowledge the wake.
func (r *A2AReply) UnmarshalJSON(raw []byte) error {
	var out struct {
		Queued  bool
		Session proto.Session
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*r = A2AReply{queued: out.Queued}
	if out.Session.StartError == "" {
		r.started = out.Session.SessionID
	}
	return nil
}

// Receipt distinguishes confirmed refusals from a call whose reply went
// missing. Only a confirmed refusal allows retrying without checking the echo.
func (r A2AReply) Receipt(method, session string, err error, assistantWake bool) (string, string) {
	switch {
	case err != nil && callerror.A2ANoDelivery(err):
		var re *rpc.Error
		switch {
		case errors.As(err, &re) && re.Code == "a2a_turn_interrupted":
			return A2AQueued, TurnInterruptedWaitingReason
		case errors.As(err, &re) && re.Code == proto.CodeAgentStopped:
			if assistantWake {
				return A2AQueued, AssistantStoppedWaitingReason
			}
			return A2AQueued, SessionStoppedWaitingReason
		case errors.Is(err, apierr.ErrOffline) || errors.As(err, &re) && re.Code == devicewire.CodeMachineOffline:
			return A2AQueued, ComputerOfflineWaitingReason
		}
		return A2AQueued, NodeBusyWaitingReason
	case err != nil:
		return A2AUncertain, ""
	case r.queued:
		return A2ASending, ""
	case method == "session.a2a.wake" && r.started != session:
		return A2AUncertain, ""
	}
	return A2ADelivered, ""
}
