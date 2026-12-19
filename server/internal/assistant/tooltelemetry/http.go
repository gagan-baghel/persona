package tooltelemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// Routes registers the full-access Manager endpoints. changed runs after a committed settings update.
func (c *Component) Routes(handle func(string, http.HandlerFunc), catalog func(context.Context) Catalog,
	sensitivity func() func(string) toolfold.Sensitivity, changed func(context.Context), inventory Inventory) {
	c.inspectRoute(handle, catalog, sensitivity, inventory)
	handle(assistantwire.RouteCapabilityUsage, ownerOnly(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		query, ctx := r.URL.Query(), r.Context()
		reply, scope, err := usageWindow(query.Get("window"), query.Get("scene"), now)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		reply, err = c.usageReport(ctx, reply, scope, func() Catalog { return catalog(ctx) }, sensitivity, now)
		if err != nil {
			c.unavailable(w, err)
			return
		}
		apierr.WriteJSON(w, reply)
	}))
	handle(assistantwire.RouteCapabilityPins, ownerOnly(func(w http.ResponseWriter, r *http.Request) {
		p, err := c.Pinning(r.Context())
		if err != nil {
			c.unavailable(w, err)
			return
		}
		apierr.WriteJSON(w, p)
	}))
	handle(assistantwire.RouteSetCapabilityPins, ownerOnly(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var in assistantwire.CapabilityPinUpdate
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-capabilities.invalid_update"))
			return
		}
		changes, err := pinChanges(in)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if code, err := validateEagerTools(changes, sensitivity, func() Catalog { return catalog(ctx) }); err != nil {
			apierr.WriteCode(w, http.StatusUnprocessableEntity, code, err)
			return
		}
		reply, err := c.savePins(ctx, in.ResetAll, changes)
		if err != nil {
			c.unavailable(w, err)
			return
		}
		changed(ctx)
		apierr.WriteJSON(w, reply)
	}))
}

func ownerOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-capabilities.owner_only"))
			return
		}
		next(w, r)
	}
}

func pinChanges(in assistantwire.CapabilityPinUpdate) ([]assistantwire.CapabilityPin, error) {
	single := in.CapabilityPin != (assistantwire.CapabilityPin{})
	batch := in.Updates != nil
	var changes []assistantwire.CapabilityPin
	switch {
	case in.ResetAll && !single && !batch:
		return nil, nil
	case single && !batch && !in.ResetAll:
		changes = []assistantwire.CapabilityPin{in.CapabilityPin}
	case batch && !single && !in.ResetAll && len(in.Updates) > 0:
		changes = in.Updates
	default:
		return nil, i18n.Err("assistant-capabilities.invalid_update")
	}
	seen := make(map[pinKey]bool, len(changes))
	for i, change := range changes {
		p, err := normalizePin(change)
		if err != nil {
			return nil, err
		}
		key := pinIdentity(p)
		if seen[key] {
			return nil, i18n.Err("assistant-capabilities.duplicate_pin")
		}
		seen[key], changes[i] = true, p
	}
	return changes, nil
}

func validateEagerTools(changes []assistantwire.CapabilityPin, sensitivity func() func(string) toolfold.Sensitivity, catalog func() Catalog) (string, error) {
	declared, current := sync.OnceValue(sensitivity), sync.OnceValue(catalog)
	for _, change := range changes {
		if change.Kind != assistantwire.CapabilityTool || change.Mode != assistantwire.CapabilityPinned {
			continue
		}
		name := change.Name
		authority := toolfold.SOTAAuthority(name)
		isAdapter := authority != name
		scene, _ := toolfold.ParseScene(change.Scene)
		compact := isAdapter && (current().compactSurface(scene) || (change.Scene == "*" && current().sotaMain))
		classified := toolfold.SensitivityOf(name, declared())
		if compact {
			classified = toolfold.SOTASensitivityOf(name, declared())
		}
		if classified == toolfold.SensitivityHigh {
			return "sensitive_tool_locked", i18n.Err("assistant-capabilities.sensitive_tool", i18n.Args{"name": name})
		}
		available := !isAdapter && builtinNames()[name]
		if compact {
			available = current().hasTool(authority)
		}
		if !available && !current().hasTool(name) {
			return "capability_tool_unknown", i18n.Err("assistant-capabilities.unknown_tool", i18n.Args{"name": name})
		}
	}
	return "", nil
}

func (c *Component) unavailable(w http.ResponseWriter, err error) {
	c.logf("capabilities: %v", err)
	apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-capabilities.unavailable"))
}
