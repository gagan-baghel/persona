package node

import "context"

func init() {
	nodeRPC("assistant.aside_promote", (*Node).promoteAsideRPC)
}

type sidePromoteParams struct {
	SessionID string `json:"session_id"`
}

func (n *Node) promoteAsideRPC(ctx context.Context, p sidePromoteParams) (map[string]string, error) {
	return n.promoteSide(ctx, p.SessionID, true)
}

// Promotion is an owner's explicit action. It preserves the transcript and id, detaches the side, and restarts an
// idle Assistant process on its next message so its tool set and sandbox follow an ordinary conversation's settings.
func (n *Node) promoteSide(ctx context.Context, id string, assistant bool) (map[string]string, error) {
	if err := n.awaitStateLoaded(ctx); err != nil {
		return nil, err
	}
	unlock := n.execution().Recovery().Take(id)
	defer unlock()
	st, exists := n.state.get(id)
	if !exists || (st.SideOf == "" && !st.SidePromoted) || (n.isAssistantSession(id) != assistant) {
		return nil, refusal("side_unsupported", "That conversation is not a side question", nil)
	}
	if st.SidePromoted {
		return map[string]string{"session_id": id}, nil
	}
	session, listed := n.sideParent(ctx, id)
	if !listed || sideRunning(session) || n.assistantBusy(id) || n.runtimeSideBusy(id) {
		return nil, refusal("conversation_busy", "Wait for the side question to finish before continuing as a regular conversation", nil)
	}
	if assistant {
		if st.Origin != originAside {
			return nil, refusal("aside_unsupported", "That conversation is not a side question", nil)
		}
		n.forgetCacheWarm(id)
		n.cancelAssistantRecovery(id)
		if p := n.takeAssistant(id); p != nil {
			if stopAndWait([]*assistantProc{p}) != 0 {
				return nil, refusal("conversation_busy", "The side question process is still stopping", nil)
			}
		}
	}
	n.state.update(id, func(v *sessionState) bool {
		v.SideOf, v.SidePromoted = "", true
		if assistant {
			v.Origin, v.OriginKnown = "user", true
		}
		return true
	})
	n.notifySessions()
	return map[string]string{"session_id": id}, nil
}

// runtimeSideBusy: a runtime is running a turn of side chat id even though its last listed row has not said so yet
// (an Antigravity companion keeps the turn on its connection until the row's next snapshot).
func (n *Node) runtimeSideBusy(id string) bool {
	h, _, _ := n.runtimes.belongs(id)
	return h != nil && h.assistant() && n.runtimes.agyTurnActive(h, id)
}
