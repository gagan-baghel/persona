package turnresume

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// HandleSendRPC arms the guarded re-entry for a manager send: a fenced
// automatic resume or the ordinary settled answer_again. It returns ctx
// unchanged for any other method.
func HandleSendRPC(ctx context.Context, d Deps, method string, raw json.RawMessage, sessionID, newSessionID string) (context.Context, error) {
	switch method {
	case assistantwire.DeviceAssistantResumeTurn:
		req, err := Decode(raw, sessionID, newSessionID)
		if err != nil {
			return ctx, err
		}
		if err := Current(ctx, d, sessionID, req); err != nil {
			return ctx, err
		}
		return With(ctx, req), nil
	case assistantwire.DeviceAssistantAnswerAgain:
		after, err := DecodeAnswerAgain(raw, sessionID, newSessionID)
		if err != nil {
			return ctx, err
		}
		return WithAnswerAgain(ctx, after), nil
	default:
		return ctx, nil
	}
}
