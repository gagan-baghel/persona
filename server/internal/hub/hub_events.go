package hub

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The hub's typed events whose payload is a type proto cannot name (typed core plan P7, #15397); the rest are in
// proto/hub_events.go. As there, fields go in the alphabetical order of their JSON names, so the bytes are those of
// the map[string]any the hub sent before.

// fleetEvent is the fleet with every number, for the open apps (liveActivities.broadcast).
type fleetEvent struct {
	Fleet assistantwire.FleetState `json:"fleet"`
	Type  proto.HubEventType       `json:"type"`
}

func newFleetEvent(st assistantwire.FleetState) fleetEvent {
	return fleetEvent{Fleet: st, Type: proto.FleetEventType}
}

func (fleetEvent) HubEventType() proto.HubEventType { return proto.FleetEventType }

// hubUpdateEvent is the hub's own update status (updater.broadcastStatus).
type hubUpdateEvent struct {
	Redacted bool               `json:"redacted,omitempty"`
	Type     proto.HubEventType `json:"type"`
	Update   updateView         `json:"update"`
}

func newHubUpdateEvent(view updateView) hubUpdateEvent {
	return hubUpdateEvent{Type: proto.HubUpdateEventType, Update: view}
}

func (hubUpdateEvent) HubEventType() proto.HubEventType { return proto.HubUpdateEventType }
