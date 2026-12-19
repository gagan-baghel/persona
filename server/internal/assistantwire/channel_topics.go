package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

type ChannelTopicID string

type ChannelThreadBinding struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
	At        time.Time         `json:"at"`
}

type ChannelTopic struct {
	Generation    uint64               `json:"generation"`
	Binding       ChannelThreadBinding `json:"binding"`
	StructuredKey string               `json:"structured_key,omitempty"`
}

type ChannelTopics struct {
	Entities map[ChannelTopicID]ChannelTopic `json:"entities"`
	Aliases  map[string]ChannelTopicID       `json:"aliases"`
}
