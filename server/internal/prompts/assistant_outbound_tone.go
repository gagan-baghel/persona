package prompts

// AssistantOutboundToneAdapt instructs a direct API model to adapt only the
// sender voice (grammatical person, self-reference, and opening/sign-off) of an
// outbound message draft when switching between bot and owner identities.
type AssistantOutboundToneAdapt struct {
	Direction       string // "bot_to_user" or "user_to_bot"
	OwnerName       string // server-derived owner display name; empty when unset
	Language        string // human language hint for fallback phrasing when draft language is ambiguous
	DraftTag        string // per-request random nonce XML-like delimiter tag name (e.g. "draft_<hex>")
	StyleSamplesTag string // optional per-request random nonce tag for untrusted owner style samples (bot_to_user only)
	StyleProfileTag string // optional per-request random nonce tag for cold-start KB communication_style (bot_to_user only)
	// ToneCard is the owner's tone card bound where the message goes, already inside its guardrail (RenderToneCard,
	// as the owner): bot_to_user only; empty renders the prompt as it was before cards.
	ToneCard string
}

// RenderAssistantOutboundToneAdapt renders the system prompt for outbound tone adaptation.
func RenderAssistantOutboundToneAdapt(m AssistantOutboundToneAdapt) string {
	if m.Direction != "bot_to_user" {
		m.StyleSamplesTag = ""
		m.StyleProfileTag = ""
		m.ToneCard = ""
	}
	return render("assistant/outbound_tone_adapt", m)
}
