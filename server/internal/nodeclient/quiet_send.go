package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// QuietSendNode makes one conversation.quiet_send request over node.sock. It never retries automatically.
func QuietSendNode(ctx context.Context, dial Dialer, req assistantwire.QuietSendRequest) (assistantwire.QuietSendReply, error) {
	in, _ := json.Marshal(req)
	line, err := dial(ctx, Request{Kind: assistantwire.MethodConversationQuietSend, Input: in})
	if err != nil {
		return assistantwire.QuietSendReply{}, err
	}
	var rep assistantwire.QuietSendReply
	if err := json.Unmarshal(line, &rep); err != nil {
		return assistantwire.QuietSendReply{}, fmt.Errorf("bad answer from the Persona node: %w", err)
	}
	if rep.Status == "" && rep.Reason != "" {
		// An old node answers an unknown kind with only {"error":"unknown kind"}.
		rep.Status = assistantwire.QuietSendUnavailable
	}
	switch rep.Status {
	case assistantwire.QuietSendOK:
		if !rep.Kept || rep.ConversationID == "" {
			return assistantwire.QuietSendReply{}, errors.New("bad answer from the Persona node: an ok reply has no kept receipt")
		}
	case assistantwire.QuietSendInvalid, assistantwire.QuietSendFailed, assistantwire.QuietSendUnavailable:
	default:
		return assistantwire.QuietSendReply{}, fmt.Errorf("bad answer from the Persona node: unknown status %q", rep.Status)
	}
	return rep, nil
}
