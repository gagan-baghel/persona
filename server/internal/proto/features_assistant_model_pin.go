package proto

// FeatureAssistantModelPickPin advertises pinning an assistant conversation's own model: PUT
// /api/v1/assistant/conversations/{id}/model takes "pinned" (alone, to pin or unpin the pick it has), and model_pick
// carries pinned. Switch all models never makes a pinned conversation follow the defaults (skip code
// pinned_conversation; docs/assistant/model-config.md "Pinning a conversation's model"). A client without it shows no
// pin control.
const FeatureAssistantModelPickPin = "assistant_model_pick_pin"

func init() { Features = append(Features, FeatureAssistantModelPickPin) }
