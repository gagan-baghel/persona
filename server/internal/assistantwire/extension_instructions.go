package assistantwire

// ExtensionInstructionBlock is one enabled extension's aggregated assistant instruction block.
// Concatenating every block's Content reproduces the exact inline instructions string.
type ExtensionInstructionBlock struct {
	Extension   string `json:"extension"`
	DisplayName string `json:"display_name,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Content     string `json:"content"`
	Body        string `json:"body,omitempty"`
}
