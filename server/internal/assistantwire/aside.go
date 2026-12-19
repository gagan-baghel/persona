package assistantwire

// A side chat of an assistant conversation (docs/assistant/assistant.md "Side chats"), relayed to the manager.
func init() {
	Routes = append(Routes, "POST /api/v1/assistant/conversations/{id}/aside", "POST /api/v1/assistant/conversations/{id}/aside/promote")
}
