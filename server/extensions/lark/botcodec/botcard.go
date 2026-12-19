package botcodec

import "encoding/json"

// CardEntityContent encodes an interactive message referencing an existing card.
func CardEntityContent(id string) string {
	b, _ := json.Marshal(map[string]any{"type": "card", "data": map[string]any{"card_id": id}})
	return string(b)
}

// ProgressLiveID identifies the streaming text element in a progress card.
const ProgressLiveID = "live"
