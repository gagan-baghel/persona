package clientop

import (
	"cmp"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
)

type deliveryMeta struct {
	Delivered string `json:"delivered"`
	Retryable bool   `json:"retryable"`
}

func parseDeliveryMeta(re *rpc.Error) deliveryMeta {
	var data deliveryMeta
	if re != nil && len(re.Data) > 0 {
		_ = json.Unmarshal(re.Data, &data)
	}
	return data
}

// DeadlineDeliveredNone reports whether err carries a devicewire.CodeDeadline RPC error
// whose data explicitly confirms nothing was delivered ("delivered": "none").
func DeadlineDeliveredNone(err error) bool {
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != devicewire.CodeDeadline {
		return false
	}
	return parseDeliveryMeta(re).Delivered == "none"
}

// ClassifyHeldStartNodeErr classifies a node-stage error during held-start replay.
// A CodeDeadline refusal that explicitly proves delivered:"none" is classified as NotSent
// when retryable (or Refused when not retryable), while a bare CodeDeadline without
// delivered:"none" stays Unclear so nothing is replayed blindly.
func ClassifyHeldStartNodeErr(err error, body []byte, offline, managerOffline bool, reason func([]byte) string) devicewire.ReplayHeldStartReply {
	if err == nil {
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeUnclear}
	}
	if offline {
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeNotSent}
	}
	if managerOffline || errors.Is(err, rpc.ErrDropped) {
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeUnclear}
	}
	var re *rpc.Error
	if !errors.As(err, &re) {
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeUnclear}
	}
	data := parseDeliveryMeta(re)
	if re.Code == devicewire.CodeDeadline {
		if data.Delivered == "none" {
			if data.Retryable {
				return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeNotSent}
			}
			return devicewire.ReplayHeldStartReply{
				Outcome: devicewire.ReplayOutcomeRefused,
				Reason:  cmp.Or(reason(body), textfmt.Clip(textfmt.OneLine(cmp.Or(re.Message, re.Code)), 300)),
			}
		}
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeUnclear}
	}
	if re.Code == devicewire.CodeNodeClosed || data.Delivered == "unknown" {
		return devicewire.ReplayHeldStartReply{Outcome: devicewire.ReplayOutcomeUnclear}
	}
	return devicewire.ReplayHeldStartReply{
		Outcome: devicewire.ReplayOutcomeRefused,
		Reason:  cmp.Or(reason(body), textfmt.Clip(textfmt.OneLine(cmp.Or(re.Message, re.Code)), 300)),
	}
}
