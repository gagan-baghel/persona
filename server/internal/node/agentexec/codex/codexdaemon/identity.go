package codexdaemon

// RolloutHomes lists the homes to scan for a pane's rollouts: the node's own
// home first, the observed home when it differs, then every configured home
// other than those two, preserving first-seen order.
func RolloutHomes(local, observed string, configured []string) []string {
	homes := []string{local}
	if observed != "" && observed != local {
		homes = []string{observed, local}
	}
	for _, home := range configured {
		if home != local && home != observed {
			homes = append(homes, home)
		}
	}
	return homes
}

// OtherProduct reports whether an id belongs to another product: a Claude
// transcript file, a live non-Codex agent, or a path under /projects/, unless
// it is the assistant's own source.
func OtherProduct(fileClaude, liveOtherAgent, pathUnderProjects, ownAssistantSource bool) bool {
	return (fileClaude || liveOtherAgent || pathUnderProjects) && !ownAssistantSource
}
