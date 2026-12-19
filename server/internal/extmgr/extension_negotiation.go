package extmgr

import (
	"time"

	"github.com/nwverse/persona/server/internal/extension/negotiation"
)

const (
	interactiveUIActionCallBudget = 35 * time.Second
	uiActionDeadlineVersion       = 1
)

// uiActionCallBudget keeps the legacy extension-ID fallback only for a process whose initialize reply omitted
// host_capabilities. Any explicit declaration, including an empty one, uses negotiatedUIActionCallBudget instead.
func uiActionCallBudget(extensionID, uiID, action string, capabilities negotiation.Set) time.Duration {
	if capabilities == nil {
		if isOnePasswordCheckAgain(extensionID, uiID, action) {
			return opAuthorizeCallBudget
		}
		return uiTimeout
	}
	return negotiatedUIActionCallBudget(uiID, capabilities)
}

// negotiatedUIActionCallBudget deliberately has no extension ID, action ID or package version input. A contribution
// that explicitly supports ui.action gets at most the host's interactive budget; a smaller extension bound wins.
// Missing, unknown, invalid or unsupported declarations keep the ordinary UI timeout.
func negotiatedUIActionCallBudget(uiID string, capabilities negotiation.Set) time.Duration {
	answer := capabilities.Negotiate(negotiation.Request{
		Capability:    negotiation.UIActionDeadline,
		Contribution:  uiID,
		Method:        negotiation.UIActionMethod,
		MaxVersion:    uiActionDeadlineVersion,
		MaxDeadlineMS: interactiveUIActionCallBudget.Milliseconds(),
	})
	if answer.Status != negotiation.Supported || answer.DeadlineMS <= 0 {
		return uiTimeout
	}
	return time.Duration(answer.DeadlineMS) * time.Millisecond
}
