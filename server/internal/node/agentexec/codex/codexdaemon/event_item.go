package codexdaemon

import "encoding/json"

// RemoteEventItem is the `item` object of a Codex app-server event. Some
// servers nest it under `payload`; UnmarshalJSON accepts both shapes.
type RemoteEventItem = remoteEventItem

type remoteEventItem struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Text    string `json:"text"`
	Changes []struct {
		Path string `json:"path"`
	} `json:"changes"`
}

// UnmarshalJSON reads either a flat item or an envelope carrying the item in
// its payload field.
func (it *remoteEventItem) UnmarshalJSON(raw []byte) error {
	type plain remoteEventItem
	var envelope struct {
		Payload json.RawMessage `json:"payload"`
		*plain
	}
	envelope.plain = (*plain)(it)
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if len(envelope.Payload) > 0 && string(envelope.Payload) != "null" {
		return json.Unmarshal(envelope.Payload, (*plain)(it))
	}
	return nil
}
