package proto

// FeatureAssistantAside: the manager takes POST /api/v1/assistant/conversations/{id}/aside (docs/assistant/assistant.md
// "Side chats"): a read-only side chat of an assistant conversation that knows it and folds under it. Clients offer
// "Ask on the side…" on an assistant conversation only on a hub that lists it.
const FeatureAssistantAside = "assistant_aside"

func init() { Features = append(Features, FeatureAssistantAside) }
