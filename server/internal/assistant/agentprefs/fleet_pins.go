package agentprefs

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ---- pins ----

// SetPins stores the hub's pinned spaces and sessions (from Hello.Pins or fleet.pins, #18806).
func (c *Component) SetPins(p assistantwire.Pins) {
	cp := assistantwire.Pins{Spaces: models.NonNil(p.Spaces), Sessions: models.NonNil(p.Sessions)}
	c.pinsMu.Lock()
	c.pins = &cp
	c.pinsMu.Unlock()
}

// PinsNow is the last pins snapshot received from the hub as it is, not copied: SetPins replaces it whole and nothing
// writes it in place, so a reader on every list (toldList) copies nothing. Empty before the first sync.
func (c *Component) PinsNow() assistantwire.Pins {
	c.pinsMu.Lock()
	defer c.pinsMu.Unlock()
	if c.pins == nil {
		return assistantwire.Pins{}
	}
	return *c.pins
}

// LoadPins returns the last pins snapshot received from the hub (empty before the first sync).
func (c *Component) LoadPins() assistantwire.Pins {
	c.pinsMu.Lock()
	defer c.pinsMu.Unlock()
	if c.pins == nil {
		return assistantwire.Pins{Spaces: []string{}, Sessions: []string{}}
	}
	return assistantwire.Pins{
		Spaces:   slices.Clone(c.pins.Spaces),
		Sessions: slices.Clone(c.pins.Sessions),
	}
}
