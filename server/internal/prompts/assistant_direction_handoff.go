package prompts

// DirectionHandoff is what a replacement direction conversation is told about the previous direction conversation
// (assistant/direction_handoff).
type DirectionHandoff struct {
	Language      string
	FromID        string
	DirectionName string
	Until         string
	Summary       string
	Recent        []HandoffTurn
	Text          string
}

// RenderDirectionHandoff renders assistant/direction_handoff.
func RenderDirectionHandoff(h DirectionHandoff) string {
	return render("assistant/direction_handoff", h)
}
