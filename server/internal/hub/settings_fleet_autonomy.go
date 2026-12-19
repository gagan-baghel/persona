package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// settings_fleet_autonomy.go owns the one switch of the owner's that the Web app's settings page toggles and no Agent
// may reach: manager.json's assistant.internal_fleet_autonomy (the audited cardless pass for a pure internal periodic
// check or patrol the owner asked for in a conversation).
//
// The key is deliberately outside every surface an Agent has: it is not a persona_settings key (self_settings.go
// lists none of it, so the tool answers "no setting ..."), it is not an MCP tool argument, and it is not in
// extwire.RouteScopes, so an extension's, a scoped, a read-only or an answer-only credential is refused on the route
// by auth before a handler runs. It is written straight into the manager's own file (never into hub.json, Postgres, or
// the hello), which is where the manager reads it (assistant/ownconfig) — so the hub cannot turn it on by itself
// either, and a hub.json that claims it changes nothing.
//
// Every switch of it is recorded: a durable record under hub_settings (one per change, plus the last one the page
// shows) and a log line. A record that cannot be written leaves the file alone, so no change is ever unrecorded.

const (
	// fleetAutonomyKey is manager.json's key: the section and the field, as the file spells them.
	fleetAutonomySection = "assistant"
	fleetAutonomyField   = "internal_fleet_autonomy"
	// fleetAutonomySwitch is the same switch as the audit records name it.
	fleetAutonomySwitch = "assistant.internal_fleet_autonomy"
	// fleetAutonomyLogPrefix is the key prefix of the per-change audit records kept in hub_settings.
	fleetAutonomyLogPrefix = "audit.owner_settings.fleet_autonomy."
	// fleetAutonomyLastKey is the record the settings page reads back as the last change.
	fleetAutonomyLastKey = "settings.fleet_autonomy.last_change"
)

// fleetAutonomyState is what the page shows and what it wrote.
type fleetAutonomyState struct {
	// Enabled is the value in manager.json now (false when the key is absent: the switch is off unless set).
	Enabled bool `json:"enabled"`
	// Configured is whether the key is in the file at all: false means "never set", which reads as off.
	Configured bool `json:"configured"`
	// Applied is whether a manager is connected to take the change; false means it applies when one connects.
	Applied bool `json:"applied"`
	// LastChange is the last recorded switch of it, when one was recorded.
	LastChange *fleetAutonomyChange `json:"last_change,omitempty"`
}

// fleetAutonomyChange is one recorded switch: who set what, from what, and when.
type fleetAutonomyChange struct {
	At       time.Time `json:"at"`
	Enabled  bool      `json:"enabled"`
	Before   bool      `json:"before"`
	Actor    string    `json:"actor"`
	ActorDev string    `json:"device,omitempty"` // the device's own name, when it has one
	Result   string    `json:"result"`           // saved | refused | not_applied
}

// fleetAutonomyFile is the manager.json the built-in manager reads: "" for a manager that is not the hub's own to
// place (an external one, or one running as its own service on another machine), where the hub must not write.
func (h *Hub) fleetAutonomyFile() (string, error) {
	if h.cfg.Assistant.External {
		return "", errors.New("this assistant runs elsewhere: set " + fleetAutonomySwitch +
			" in its own manager.json, on the machine it runs on")
	}
	return managerconf.DefaultFile(h.cfg.dir), nil
}

// readFleetAutonomy reads the switch from the file. A missing file or key is off and not configured; a file that does
// not read is an error (the page must not show a value the file does not have).
func readFleetAutonomy(file string) (enabled, configured bool, err error) {
	raw, err := managerconf.ReadFile(file)
	if err != nil {
		return false, false, err
	}
	o, err := managerconf.ParseObject(raw)
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	}
	a, err := o.Object(fleetAutonomySection)
	if err != nil {
		return false, false, err
	}
	v, ok := a.Get(fleetAutonomyField)
	if !ok || strings.TrimSpace(string(v)) == "null" {
		return false, false, nil
	}
	var on bool
	if err := json.Unmarshal(v, &on); err != nil {
		return false, true, fmt.Errorf("%s: %s.%s: %w", file, fleetAutonomySection, fleetAutonomyField, err)
	}
	return on, true, nil
}

// writeFleetAutonomy sets the key in the file atomically, leaving every other key of it as it was (managerconf.Edit
// keeps the keys this build does not know).
func writeFleetAutonomy(file string, on bool) error {
	return managerconf.Edit(file, func(o *managerconf.Object) error {
		a, err := o.Object(fleetAutonomySection)
		if err != nil {
			return err
		}
		if err := a.Set(fleetAutonomyField, on); err != nil {
			return err
		}
		o.SetObject(fleetAutonomySection, a)
		return nil
	})
}

// clearFleetAutonomy takes the key out again (the file did not have it before the change).
func clearFleetAutonomy(file string) error {
	return managerconf.Edit(file, func(o *managerconf.Object) error {
		a, err := o.Object(fleetAutonomySection)
		if err != nil {
			return err
		}
		a.Del(fleetAutonomyField)
		o.SetObject(fleetAutonomySection, a)
		return nil
	})
}

// fleetAutonomyLast is the last recorded change, when there is one.
func (h *Hub) fleetAutonomyLast(ctx context.Context) (*fleetAutonomyChange, error) {
	if h.store == nil {
		return nil, nil
	}
	var c fleetAutonomyChange
	ok, err := h.store.Setting(ctx, fleetAutonomyLastKey, &c)
	if err != nil || !ok {
		return nil, err
	}
	return &c, nil
}

// recordFleetAutonomy keeps the change: one record per switch (its own key, so none overwrites another) and the one
// the page reads back. Not silent: a failure here is returned, and the caller undoes the file write.
func (h *Hub) recordFleetAutonomy(ctx context.Context, c fleetAutonomyChange) error {
	if h.store == nil {
		return errors.New("the audit record needs the database")
	}
	key := fleetAutonomyLogPrefix + c.At.UTC().Format("20060102T150405.000000000Z")
	if err := h.store.PutSetting(ctx, key, c); err != nil {
		return err
	}
	return h.store.PutSetting(ctx, fleetAutonomyLastKey, c)
}

// fleetAutonomyRoutes serves GET/PUT /api/v1/settings/fleet-autonomy for the owner's own signed-in device only.
func (h *Hub) fleetAutonomyRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/settings/fleet-autonomy", h.getFleetAutonomy)
	api.HandleFunc("PUT /api/v1/settings/fleet-autonomy", h.putFleetAutonomy)
}

func (h *Hub) getFleetAutonomy(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r.Context())
	if !userDeviceWrite(p) {
		writeErrCode(w, http.StatusForbidden, codeOwnerOnly, errFleetAutonomyOwnerOnly)
		return
	}
	file, err := h.fleetAutonomyFile()
	if err != nil {
		writeErrCode(w, http.StatusConflict, codeFleetAutonomyNotLocal, err)
		return
	}
	on, configured, err := readFleetAutonomy(file)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	state := fleetAutonomyState{Enabled: on, Configured: configured, Applied: h.busConnOf(assistantwire.AssistantID) != nil}
	if last, err := h.fleetAutonomyLast(r.Context()); err != nil {
		h.logf("settings: read the last %s change: %v", fleetAutonomySwitch, err)
	} else {
		state.LastChange = last
	}
	writeJSON(w, state)
}

func (h *Hub) putFleetAutonomy(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r.Context())
	if !userDeviceWrite(p) {
		writeErrCode(w, http.StatusForbidden, codeOwnerOnly, errFleetAutonomyOwnerOnly)
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &body, 1<<10); err != nil || body.Enabled == nil {
		writeBodyErr(w, err, errors.New(`enabled is required`))
		return
	}
	file, err := h.fleetAutonomyFile()
	if err != nil {
		writeErrCode(w, http.StatusConflict, codeFleetAutonomyNotLocal, err)
		return
	}
	on, configured, err := readFleetAutonomy(file)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	change := fleetAutonomyChange{At: time.Now().UTC(), Enabled: *body.Enabled, Before: on, Actor: fleetAutonomyActor(p), ActorDev: p.Name}
	if !configured || on != *body.Enabled {
		if err := writeFleetAutonomy(file, *body.Enabled); err != nil {
			h.logf("settings: write %s: %v", fleetAutonomySwitch, err)
			change.Result = "not_applied"
			_ = h.recordFleetAutonomy(r.Context(), change)
			writeErr(w, http.StatusServiceUnavailable, errors.New("the setting could not be written"))
			return
		}
		change.Result = "saved"
	} else {
		change.Result = "saved" // the same value asked for again: still recorded, so a page's retry leaves a trace
	}
	if err := h.recordFleetAutonomy(r.Context(), change); err != nil {
		if change.Result == "saved" {
			// No unrecorded change: the file goes back to exactly what it was (the key as it was, or absent).
			if configured {
				_ = writeFleetAutonomy(file, on)
			} else {
				_ = clearFleetAutonomy(file)
			}
		}
		h.logf("settings: record %s: %v", fleetAutonomySwitch, err)
		writeErr(w, http.StatusServiceUnavailable, errors.New("the change could not be recorded: nothing changed"))
		return
	}
	h.logf("settings: %s = %v by %s (was %v)", fleetAutonomySwitch, *body.Enabled, change.Actor, on)
	h.managerUpdated(assistantwire.AssistantID) // the manager reads its file again (manager.updated)
	writeJSON(w, fleetAutonomyState{Enabled: *body.Enabled, Configured: true, Applied: h.busConnOf(assistantwire.AssistantID) != nil, LastChange: &change})
}

// fleetAutonomyActor names who switched it, from the credential the hub authenticated: never what a client claims.
func fleetAutonomyActor(p principal) string {
	if p.ID != "" {
		return "device:" + p.ID
	}
	return "hub-token"
}

// The answers the route gives when it refuses.
var (
	errFleetAutonomyOwnerOnly = errors.New("only your own signed-in device may read or change this switch")
	codeOwnerOnly             = "owner_only"
	codeFleetAutonomyNotLocal = "manager_not_local"
)
