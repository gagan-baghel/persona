package prompts

// RoutedCard describes the pending interaction and how its reviewer can answer it.
type RoutedCard struct {
	Language, Source, Kind        string
	InteractionID, Machine        string
	SessionID, Tool, Ask          string
	Supervisory, Answer, Approval bool
	A2A                           bool // an agent rung answers on its A2A task (a2a_send), not with interaction_answer
	ConfirmOutbound               bool
	Target                        OutboundCardTarget
}

// OutboundCardTarget carries only the target address and open to-do authorization facts.
type OutboundCardTarget struct {
	Machine, SessionID, TodoID                   string
	CallerOwnsOrSupervises, MainOwnsOrSupervises bool
}

func RenderRoutedCard(a RoutedCard) string { return render("assistant/routed_card", a) }
