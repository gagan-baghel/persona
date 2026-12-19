package tooltelemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/toolfold"
)

const pinningKey = "assistant.capability_pinning"

var errDatabaseUnavailable = errors.New("capability database unavailable")

type capabilityKey struct {
	kind assistantwire.CapabilityUsageKind
	name string
}

type pinKey struct {
	capabilityKey
	scene string
}

func pinIdentity(p assistantwire.CapabilityPin) pinKey {
	return pinKey{capabilityKey: capabilityKey{p.Kind, p.Name}, scene: p.Scene}
}

type pins map[pinKey]assistantwire.CapabilityPinMode

func entryScene(scene toolfold.Scene) bool {
	switch scene {
	case toolfold.SceneMain, toolfold.SceneLeader, toolfold.SceneOrdinary, toolfold.SceneSpace:
		return true
	default:
		return false
	}
}

func normalizePin(p assistantwire.CapabilityPin) (assistantwire.CapabilityPin, error) {
	p.Scene = cmp.Or(p.Scene, "*")
	scene, _ := toolfold.ParseScene(p.Scene)
	p.Name = strings.TrimSpace(p.Name)
	if p.Kind == assistantwire.CapabilityTool {
		p.Name = compat.MCPToolIdentity(p.Name)
	}
	if !p.Kind.Valid() || p.Kind == assistantwire.CapabilityCLITool || !validName(p.Name) || (p.Scene != "*" && !entryScene(scene)) {
		return p, i18n.Err("assistant-capabilities.invalid_pin")
	}
	switch p.Mode {
	case assistantwire.CapabilityPinDefault, assistantwire.CapabilityPinned, assistantwire.CapabilityFolded:
		return p, nil
	default:
		return p, i18n.Err("assistant-capabilities.invalid_pin")
	}
}

func (p pins) apply(changes []assistantwire.CapabilityPin) {
	for _, change := range changes {
		key := pinIdentity(change)
		if change.Mode == assistantwire.CapabilityPinDefault {
			delete(p, key)
		} else {
			p[key] = change.Mode
		}
	}
}

func (p pins) mode(key capabilityKey, scene toolfold.Scene) assistantwire.CapabilityPinMode {
	return cmp.Or(p[pinKey{key, scene.Name()}], p[pinKey{key, "*"}], assistantwire.CapabilityPinDefault)
}

// canonicalTaskPins attributes legacy to-do pins to the canonical compact task tools for reports
// of the compact surface and the cross-scene aggregate. A direct canonical choice wins over an
// alias, and legacy surfaces keep their own names untouched.
func (p pins) canonicalTaskPins() pins {
	out := make(pins, len(p))
	var aliases []pinKey
	for key, mode := range p {
		if key.kind == assistantwire.CapabilityTool && toolfold.LegacyTaskTool(key.name) {
			aliases = append(aliases, key)
			continue
		}
		out[key] = mode
	}
	slices.SortFunc(aliases, func(a, b pinKey) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.scene, b.scene))
	})
	for _, key := range aliases {
		canonical := key
		canonical.name = toolfold.CanonicalTaskTool(key.name)
		if _, chosen := out[canonical]; !chosen {
			out[canonical] = p[key]
		}
	}
	return out
}

func (p pins) option(scene toolfold.Scene) toolfold.Option {
	var pinned, folded []string
	if entryScene(scene) {
		for key := range p {
			if key.kind != assistantwire.CapabilityTool || (key.scene != scene.Name() && key.scene != "*") {
				continue
			}
			if key.scene == "*" && p[pinKey{key.capabilityKey, scene.Name()}] != "" {
				continue
			}
			switch p[key] {
			case assistantwire.CapabilityPinned:
				pinned = append(pinned, key.name)
			case assistantwire.CapabilityFolded:
				folded = append(folded, key.name)
			}
		}
	}
	return toolfold.WithPinOverrides(pinned, folded)
}

func (p pins) wire() assistantwire.CapabilityPinning {
	reply := assistantwire.CapabilityPinning{Overrides: make([]assistantwire.CapabilityPin, 0, len(p))}
	for _, key := range slices.SortedFunc(maps.Keys(p), comparePins) {
		reply.Overrides = append(reply.Overrides, assistantwire.CapabilityPin{Kind: key.kind, Name: key.name, Scene: key.scene, Mode: p[key]})
	}
	return reply
}

func comparePins(a, b pinKey) int {
	return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.name, b.name), cmp.Compare(a.scene, b.scene))
}

func decodePins(raw json.RawMessage) (pins, error) {
	p := make(pins)
	if len(raw) == 0 {
		return p, nil
	}
	var saved assistantwire.CapabilityPinning
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, err
	}
	p.apply(saved.Overrides)
	return p, nil
}

func (c *Component) readPins(ctx context.Context) (pins, error) {
	store := c.database()
	if store == nil {
		return nil, errDatabaseUnavailable
	}
	var saved json.RawMessage
	if _, err := store.Setting(ctx, pinningKey, &saved); err != nil {
		return nil, err
	}
	return decodePins(saved)
}

// PinOption reads the current overrides on a full discovery reply. Discovery can use the scene defaults if the
// settings store is unavailable. The caller still supplies the tool sensitivity gate on every list.
func (c *Component) PinOption(ctx context.Context, scene toolfold.Scene) toolfold.Option {
	if c == nil || !entryScene(scene) {
		return toolfold.WithPinOverrides(nil, nil)
	}
	p, err := c.readPins(ctx)
	if err != nil && !errors.Is(err, errDatabaseUnavailable) {
		c.logf("capability pinning: read: %v", err)
	}
	return p.option(scene)
}

func (c *Component) savePins(ctx context.Context, reset bool, changes []assistantwire.CapabilityPin) (assistantwire.CapabilityPinning, error) {
	store := c.database()
	if store == nil {
		return assistantwire.CapabilityPinning{}, errDatabaseUnavailable
	}
	var reply assistantwire.CapabilityPinning
	_, err := store.UpdateSetting(ctx, pinningKey, func(raw json.RawMessage) (json.RawMessage, error) {
		if reset {
			raw = nil
		}
		p, err := decodePins(raw)
		if err != nil {
			return nil, err
		}
		p.apply(changes)
		reply = p.wire()
		return json.Marshal(reply)
	})
	return reply, err
}
