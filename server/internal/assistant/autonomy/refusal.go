package autonomy

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Refuse uses the same denied decision as an authorization check. MCP carries
// the status and recovery options in its text error, including for old sessions.
func Refuse(code string, needsOwner bool, alternatives ...string) error {
	return denyGate(code).Refusal(needsOwner, alternatives...)
}

// Refusal serializes a denied gate without including private caller or target data.
func (d GateDecision) Refusal(needsOwner bool, alternatives ...string) error {
	if d.Allowed() {
		return nil
	}
	body, _ := json.Marshal(struct {
		Status         int      `json:"status"`
		Code           string   `json:"code"`
		CanSelfRecover bool     `json:"can_self_recover"`
		Alternatives   []string `json:"alternatives"`
		NeedsOwnerCard bool     `json:"needs_owner_card"`
	}{http.StatusUnprocessableEntity, d.Reason(), !needsOwner && len(alternatives) > 0, alternatives, needsOwner})
	return errors.New(string(body))
}
