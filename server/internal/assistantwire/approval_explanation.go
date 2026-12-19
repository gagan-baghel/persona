package assistantwire

// RouteApprovalExplanation describes a pending approval occurrence without resolving it.
const RouteApprovalExplanation = "POST /api/v1/assistant/approvals/{id}/explanation"

// ApprovalExplanation is advisory display text. It carries no decision or risk classification.
type ApprovalExplanation struct {
	Explanation string `json:"explanation"`
}

func init() { Routes = append(Routes, RouteApprovalExplanation) }
