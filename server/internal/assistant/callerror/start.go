package callerror

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ProfilePreflight recognizes the hub's capability gate and the exact
// uncoded refusal from older nodes. A diagnostic quoting it is insufficient.
func ProfilePreflight(err error) bool {
	if re, ok := errors.AsType[*rpc.Error](err); ok {
		return re.Code == proto.CodeNodeOutdated || re.Code == "" && re.Message == assistantwire.ConfigDirClaudeOnly
	}
	return err != nil && err.Error() == assistantwire.ConfigDirClaudeOnly
}

// StartNotSent requires evidence about the start itself. WithStartupDelivery
// covers input writes, where a process can already exist before typing.
func StartNotSent(err error) bool {
	if err == nil || errors.Is(err, rpc.ErrDropped) {
		return false
	}
	var none bool
	re, _ := errors.AsType[*rpc.Error](err)
	if re != nil {
		switch re.Code {
		case proto.CodeStartOutcomeUnknown, assistantwire.CodeAssistantInDoubt, assistantwire.CodeChannelSendInDoubt,
			"delivery_unknown", devicewire.CodeNodeClosed, proto.CodeAgyStartTimeout:
			return false
		}
		if len(re.Data) > 0 {
			var data struct {
				Delivered json.RawMessage `json:"delivered"`
			}
			if json.Unmarshal(re.Data, &data) != nil {
				return false
			}
			none = string(data.Delivered) == `"none"`
			if data.Delivered != nil && !none {
				return false
			}
		}
	}
	if errors.Is(err, rpc.ErrNotSent) || errors.Is(err, rpc.ErrNotWritten) {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, rpc.ErrClosed) {
		return false
	}
	if errors.Is(err, apierr.ErrOffline) || errors.Is(err, apierr.ErrReconnecting) ||
		errors.Is(err, rpc.ErrSuspended) || errors.Is(err, assistantwire.ErrNoDevice) {
		return true
	}
	// A broken connection may be joined with a diagnostic from the peer.
	switch apierr.NodeCode(err) {
	case "node_unreachable":
		return false
	case "timeout":
		// Older relays also use the canonical deadline text for a
		// structured refusal during preparation.
		return none && re.Code == devicewire.CodeDeadline
	}
	if re != nil {
		switch re.Code {
		case devicewire.CodeMachineOffline, devicewire.CodeNoDevice, devicewire.CodeNodeReconnecting:
			return true
		}
	}
	return none || ProfilePreflight(err)
}
