package relaypriority

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestA2AInputPreservesIdentityAndWakeCapability(t *testing.T) {
	source := &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"}
	for _, tt := range []struct {
		resume, wakeOnSend bool
		method             string
	}{
		{false, false, "session.a2a.send"},
		{false, true, "session.a2a.send"},
		{true, false, "session.a2a.wake"},
		{true, true, "session.a2a.send"},
	} {
		method, params := A2AParams("recipient", "text", "message", source, tt.resume, tt.wakeOnSend)
		if method != tt.method || params["session_id"] != "recipient" || params["client_msg_id"] != "message" ||
			params["message_source"] != source || params["text"] != "text" {
			t.Fatalf("%+v: %s %v", tt, method, params)
		}
		if _, set := params["a2a_wake_on_send"]; set != (tt.resume && tt.wakeOnSend) || set && params["a2a_wake_on_send"] != true {
			t.Errorf("%+v: %v", tt, params)
		}
	}
}

func TestA2AReplyDistinguishesRefusalFromLostDeliveryEvidence(t *testing.T) {
	const send, wake = "session.a2a.send", "session.a2a.wake"
	stopped := &rpc.Error{Code: proto.CodeAgentStopped}
	for _, tt := range []struct {
		method        string
		reply         string
		err           error
		assistantWake bool
		state, reason string
	}{
		{send, `{}`, nil, false, "delivered", ""},
		{send, `{"queued":true}`, nil, false, "sending", ""},
		{send, `{}`, context.DeadlineExceeded, false, "uncertain", ""},
		{wake, `{"session":{"session_id":"other"}}`, nil, false, "uncertain", ""},
		{wake, `{"session":{"session_id":"recipient","start_error":"failed"}}`, nil, false, "uncertain", ""},
		{wake, `{"session":{"session_id":"recipient"}}`, nil, false, "delivered", ""},
		{send, `{}`, stopped, false, "queued", SessionStoppedWaitingReason},
		{send, `{}`, stopped, true, "queued", AssistantStoppedWaitingReason},
		{send, `{}`, apierr.ErrOffline, true, "queued", ComputerOfflineWaitingReason},
		{send, `{}`, &rpc.Error{Code: "a2a_turn_interrupted"}, true, "queued", TurnInterruptedWaitingReason},
		{send, `{}`, &rpc.Error{Code: "a2a_session_busy"}, false, "queued", NodeBusyWaitingReason},
	} {
		var reply A2AReply
		if err := json.Unmarshal([]byte(tt.reply), &reply); err != nil {
			t.Fatal(err)
		}
		state, reason := reply.Receipt(tt.method, "recipient", tt.err, tt.assistantWake)
		if state != tt.state || reason != tt.reason {
			t.Errorf("%+v: %s %q", tt, state, reason)
		}
	}
}
