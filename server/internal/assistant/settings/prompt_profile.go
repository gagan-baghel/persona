package settings

// The direct prompt profile (docs/assistant/assistant.md "Prompt profiles") is bound to the autonomous orchestration
// tier: under autonomous the main conversation is direct unless the owner stored assistant.prompt_direct = false
// (autonomy.PromptDirectSetting); under guided every conversation is standard whatever is stored, byte for byte as
// before. Only the manager decides it, from the tier, and tells the node on assistant.prepare.
const (
	// PromptDirectKey turns the direct profile off on its own under autonomous; it has no effect under guided.
	PromptDirectKey = "assistant.prompt_direct"
	// PromptProfileDirect is what assistant.prepare's prompt_profile carries to the node for the direct profile.
	PromptProfileDirect = "direct"
)
