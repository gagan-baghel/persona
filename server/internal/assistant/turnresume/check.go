package turnresume

import (
	"context"
	"encoding/json"
)

// CheckParams is the node's pre-write fence request.
type checkParams struct {
	SessionID string `json:"session_id"`
	OwnerID   string `json:"owner_client_msg_id"`
	Token     string `json:"claim_token"`
}

// CheckAllowed evaluates the manager claim-token fence for a node resume check.
func CheckAllowed(ctx context.Context, h Host, machine string, raw json.RawMessage) bool {
	var req checkParams
	if json.Unmarshal(raw, &req) != nil || req.SessionID == "" || req.OwnerID == "" || req.Token == "" {
		return false
	}
	ledger, _ := h.Store().(Ledger)
	if ledger == nil {
		return false
	}
	logical, err := h.PhysicalLogicalConversation(ctx, machine, req.SessionID)
	if err != nil || logical == nil || logical.Deleted {
		return false
	}
	allowed, err := ledger.TurnResumeCheckByToken(ctx, logical.MachineID, logical.SessionID, req.OwnerID, req.Token)
	return err == nil && allowed
}
