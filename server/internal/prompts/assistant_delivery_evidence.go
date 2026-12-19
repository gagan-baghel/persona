package prompts

type DeliveryEvidence struct {
	Lang   string
	HasPR  bool
	Checks []DeliveryEvidenceCheck
}

type DeliveryEvidenceCheck struct {
	Kind, Status, Reason, PRState, Commit string
	Verifier                              bool
	Summary, Source, Output               string
}

func RenderDeliveryEvidence(e DeliveryEvidence) string {
	return render("assistant/delivery_evidence", e)
}
