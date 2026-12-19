package tooltelemetry

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/toolfold"
)

var ErrPinsChanged = errors.New("capability pinning changed before approval")

// Pinning reads the same overrides used by the capabilities route and discovery.
func (c *Component) Pinning(ctx context.Context) (assistantwire.CapabilityPinning, error) {
	p, err := c.readPins(ctx)
	return p.wire(), err
}

// PinEdit captures the settings state an owner is asked to approve.
type PinEdit struct {
	before, after pins
	changes       []assistantwire.CapabilityPin
	reset         bool
}

// PreparePinEdit validates an update without writing it, using the same eager-tool gates as the HTTP route.
func (c *Component) PreparePinEdit(ctx context.Context, raw json.RawMessage, sensitivity func() func(string) toolfold.Sensitivity,
	catalog func() Catalog) (PinEdit, error) {
	var update assistantwire.CapabilityPinUpdate
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !json.Valid(raw) || decoder.Decode(&update) != nil {
		return PinEdit{}, i18n.Err("assistant-capabilities.invalid_update")
	}
	changes, err := pinChanges(update)
	if err != nil {
		return PinEdit{}, err
	}
	if _, err := validateEagerTools(changes, sensitivity, catalog); err != nil {
		return PinEdit{}, err
	}
	before, err := c.readPins(ctx)
	if err != nil {
		return PinEdit{}, err
	}
	after := maps.Clone(before)
	if update.ResetAll {
		clear(after)
	}
	after.apply(changes)
	return PinEdit{before: before, after: after, changes: changes, reset: update.ResetAll}, nil
}

// Preview returns the full approved values and the exact inverse patch. The inverse leaves other pins alone.
func (e PinEdit) Preview() (before, after string, restore assistantwire.CapabilityPinUpdate) {
	undo := make(pins)
	for key, mode := range e.before {
		if e.after[key] != mode {
			undo[key] = mode
		}
	}
	for key := range e.after {
		if _, existed := e.before[key]; !existed {
			undo[key] = assistantwire.CapabilityPinDefault
		}
	}
	b, _ := json.MarshalIndent(e.before.wire(), "", "  ")
	a, _ := json.MarshalIndent(e.after.wire(), "", "  ")
	return string(b), string(a), assistantwire.CapabilityPinUpdate{Updates: undo.wire().Overrides}
}

// CardFields shows only loading choices that will change.
func (e PinEdit) CardFields(l i18n.Lang) []assistantwire.CardDiffField {
	const locale = "assistant-capabilities."
	modes := func(mode assistantwire.CapabilityPinMode) string {
		mode = cmp.Or(mode, assistantwire.CapabilityPinDefault)
		return i18n.T(l, locale+"pin_mode_"+string(mode))
	}
	keys := maps.Clone(e.before)
	maps.Copy(keys, e.after)
	var fields []assistantwire.CardDiffField
	for _, key := range slices.SortedFunc(maps.Keys(keys), comparePins) {
		if e.before[key] == e.after[key] {
			continue
		}
		scene := key.scene
		if scene == "*" {
			scene = "all"
		}
		label := key.name + " · " + i18n.T(l, locale+"pin_kind_"+string(key.kind)) + " · " + i18n.T(l, locale+"pin_scene_"+scene)
		after := modes(e.after[key])
		fields = append(fields, assistantwire.CardDiffField{Label: label, Before: modes(e.before[key]), After: &after})
	}
	return fields
}

func (e PinEdit) Reset() bool { return e.reset }

// CommitPinEdit checks the approved before-image inside the same write lock used by the HTTP route.
func (c *Component) CommitPinEdit(ctx context.Context, edit PinEdit, sensitivity func() func(string) toolfold.Sensitivity,
	catalog func() Catalog) (assistantwire.CapabilityPinning, error) {
	if _, err := validateEagerTools(edit.changes, sensitivity, catalog); err != nil {
		return assistantwire.CapabilityPinning{}, err
	}
	store := c.database()
	if store == nil {
		return assistantwire.CapabilityPinning{}, errDatabaseUnavailable
	}
	after := edit.after.wire()
	_, err := store.UpdateSetting(ctx, pinningKey, func(raw json.RawMessage) (json.RawMessage, error) {
		current, err := decodePins(raw)
		if err != nil {
			return nil, err
		}
		if !maps.Equal(current, edit.before) {
			return nil, ErrPinsChanged
		}
		return json.Marshal(after)
	})
	return after, err
}

func (c *Component) usageReport(ctx context.Context, reply assistantwire.CapabilityUsage, scope capabilityScope,
	catalog func() Catalog, sensitivity func() func(string) toolfold.Sensitivity, now time.Time) (assistantwire.CapabilityUsage, error) {
	p, err := c.readPins(ctx)
	if err != nil {
		return reply, err
	}
	rows, err := c.usageRows(ctx, reply)
	if err != nil {
		return reply, err
	}
	return summarizeUsage(reply, scope, rows, catalog(), p, sensitivity(), now), nil
}

// WeeklyUsageForSettings is the report Settings opens on, the editable Main scene's (#30305): its calls, budget,
// loading states and pin or fold recommendations, omitting unused, unremarkable rows. The all-scenes aggregate has
// no budget and recommends nothing, so it cannot answer what this setting is asked.
func (c *Component) WeeklyUsageForSettings(ctx context.Context, catalog func() Catalog, sensitivity func() func(string) toolfold.Sensitivity) (string, error) {
	now := time.Now()
	window, scope, _ := usageWindow("7d", toolfold.SceneMain.Name(), now)
	report, err := c.usageReport(ctx, window, scope, catalog, sensitivity, now)
	if err != nil {
		return "", err
	}
	report.Items = slices.DeleteFunc(report.Items, func(item assistantwire.CapabilityUsageEntry) bool {
		return item.CallsTotal == 0 && item.Recommendation == assistantwire.CapabilityRecommendNone && item.PinOverride == assistantwire.CapabilityPinDefault
	})
	raw, err := json.Marshal(report)
	return string(raw), err
}
