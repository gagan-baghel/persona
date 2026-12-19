package ports_test

import (
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
)

// The parts around the assistant implement its ports as they are, checked here without the root package: a method
// one of them lost would otherwise show only where the root compiles, and for the store's interfaces not even
// there, since the root finds them on its store by type assertion. The hub's, BusHub, is the root's own (bus.go).
var (
	_ ports.Devices                  = (*devices.Devices)(nil)
	_ ports.LogicalConversationStore = (*db.DB)(nil)
	_ ports.LogicalSwitchStore       = (*db.DB)(nil)
)
