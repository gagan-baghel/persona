package devices

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/spendcap"
)

// isAgentRunMethod identifies node RPC methods that start or advance an Agent
// turn on one of the user's computers (as opposed to read-only inspection or
// interrupt/cancel controls, which are never blocked by the spending cap).
func isAgentRunMethod(method string) (source string, ok bool) {
	if devicewire.IsSessionStart(method) {
		return "agent_start", true
	}
	switch method {
	case "session.send",
		proto.MethodSessionSendUnseen,
		"session.send_once",
		"session.a2a.send",
		"session.send.a2a_idle",
		"assistant.send",
		assistantwire.DeviceAssistantAnswerAgain,
		"assistant.warm",
		proto.MethodStartContinue,
		proto.MethodStartAnswer:
		return "agent_turn", true
	default:
		return "", false
	}
}

func (d *Devices) spendCapLimiter(ctx context.Context) *spendcap.Limiter {
	if l := spendcap.LimiterFromContext(ctx); l != nil {
		return l
	}
	if d != nil && d.opts.SpendCap != nil {
		return d.opts.SpendCap
	}
	return spendcap.Default()
}

// admitAgentRun checks and accounts an Agent start or turn dispatch against
// the global spending cap before sending the RPC to the node.
func (d *Devices) admitAgentRun(ctx context.Context, machine, method string, interactive bool) error {
	source, ok := isAgentRunMethod(method)
	if !ok {
		return nil
	}
	class, existingSource := spendcap.CallerFromContext(ctx)
	if class == "" {
		if interactive {
			class = assistantwire.SpendingCapCallerInteractive
		} else {
			class = assistantwire.SpendingCapCallerAgent
		}
	}
	if existingSource != "" {
		source = existingSource
	}
	ctx = spendcap.WithCaller(ctx, class, source)
	if err := d.spendCapLimiter(ctx).AdmitAgentRun(ctx, machine, source); err != nil {
		if se, ok := spendcap.AsExceeded(err); ok {
			return se.RPCError()
		}
		return err
	}
	return nil
}

// recordAgentUsageDeltas accounts positive token deltas reported by a node
// into the global spending cap.
func (d *Devices) recordAgentUsageDeltas(machine string, deltas []proto.UsageBucket) {
	if len(deltas) == 0 {
		return
	}
	lim := d.spendCapLimiter(context.Background())
	for _, b := range deltas {
		lim.RecordAgentUsage(context.Background(), machine, b.Model, b.Agent, b.Input, b.Output, b.CacheRead, b.CacheWrite, 0)
	}
}
