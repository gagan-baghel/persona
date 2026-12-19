package prompts

// ClubAgentTracked tells the assistant which to-do a personal Agent run (club_agent_start / club_agent_send) is
// followed on; Created when Persona opened the to-do for it.
type ClubAgentTracked struct {
	TodoID  string
	Title   string
	Created bool
}

// RenderClubAgentTracked is the line added to a club_agent_start / club_agent_send result once the run is tracked.
func RenderClubAgentTracked(t ClubAgentTracked) string {
	return render("assistant/club_agent_tracked", t)
}

// RenderClubAgentTodoProperties is the JSON object of the optional to-do arguments Persona adds to club_agent_start
// and club_agent_send.
func RenderClubAgentTodoProperties() string {
	return render("assistant/club_agent_todo_properties", nil)
}
