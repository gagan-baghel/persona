package proto

// FeatureNotifyReplay is what a client declares (client_hello's features) when it handles per-device delivery IDs on
// ws_notify frames and acknowledges each with notify_ack: the hub keeps such an alert for that device until it is
// acknowledged or its retention ends, and a reconnect replays the same delivery ID (hub/notifyring.go;
// docs/protocol/protocol.md).
const FeatureNotifyReplay = "ws_notify_replay_v1"

func init() { Features = append(Features, FeatureNotifyReplay) }
