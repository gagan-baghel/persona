package proto

// FeatureAssistantTray: the hub relays each conversation's tray (#25810, docs/protocol/protocol.md "Conversation
// tray"): a manager that sorts trays sends assistant_tray messages, which a hub from before it drops. Listed always,
// as counts_view is: whether a manager sorts trays is whether its feed answers carry `tray`.
const FeatureAssistantTray = "assistant_tray"

func init() { Features = append(Features, FeatureAssistantTray) }
