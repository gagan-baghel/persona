package turnrecovery

import "github.com/nwverse/persona/server/internal/proto"

// RepeatedUpstreamFailure reports whether the node or hub classified the stopped turn as the second consecutive
// no-progress upstream failure. Account-pool exhaustion has its own retry budget and is filtered by the caller.
func RepeatedUpstreamFailure(derivedCode, recordedCode string) bool {
	return derivedCode == proto.TurnErrorUpstreamUnavailable || recordedCode == proto.TurnErrorUpstreamUnavailable
}

// EarlyUpstreamStop reports whether the second consecutive no-progress upstream failure should stop identical
// continuation now. Account-pool exhaustion and model-capacity queues have their own budgets and wait behavior.
func EarlyUpstreamStop(derivedCode, recordedCode string, accountExhausted, capacityUnavailable bool) bool {
	return !accountExhausted && !capacityUnavailable && RepeatedUpstreamFailure(derivedCode, recordedCode)
}

// GatewayBackupAllowed reports whether a stopped turn may enter the existing main-conversation gateway fallback.
// Coding-agent sessions are deliberately excluded: moving their conversation would detach the task runtime, so they
// receive the actionable stopped diagnosis instead. Account-pool and local-network failures have their own recovery.
func GatewayBackupAllowed(assistant, accountExhausted, localNetwork, gatewayFailure, invalidArgument bool) bool {
	return assistant && !accountExhausted && !localNetwork && gatewayFailure && !invalidArgument
}
