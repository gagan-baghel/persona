package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Launcher start options belong to the manager: the hub relays the request,
// and the manager checks the machine's trust and hub-configured launcher before
// asking its node. Client query parameters cannot vouch for a launcher.
func (c *Component) workSessionStartOptions(w http.ResponseWriter, r *http.Request) {
	mid := r.PathValue("mid")
	var listed struct {
		Devices  []assistantwire.Device `json:"devices"`
		Complete bool                   `json:"complete"`
		Others   []string               `json:"others"`
	}
	if err := c.host.Call(r.Context(), assistantwire.DeviceAll, assistantwire.DeviceDevicesList, map[string]any{}, &listed); err != nil {
		apierr.Call(w, err)
		return
	}
	if !listed.Complete || slices.Contains(listed.Others, mid) {
		apierr.WriteCode(w, http.StatusConflict, "machine_pending", errors.New("Confirm this computer before starting a session."))
		return
	}
	if !slices.ContainsFunc(listed.Devices, func(d assistantwire.Device) bool { return d.ID == mid }) {
		apierr.Write(w, http.StatusNotFound, ErrUnknownMachine)
		return
	}
	name := r.PathValue("name")
	params := map[string]any{"name": name}
	if l, configured := c.ConfiguredLauncher(r.Context(), mid, name); configured {
		params["configured"] = true
		params["configured_agent"] = l.AgentType
	}
	ctx, cancel := context.WithTimeout(r.Context(), 85*time.Second)
	defer cancel()
	var opts json.RawMessage
	if err := c.host.Call(ctx, mid, "session.start.options", params, &opts); err != nil {
		apierr.Call(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(opts)
}

// WorkSessionStartRoutes registers GET /api/v1/machines/{mid}/launchers/{name}/start-options (workSessionStartOptions).
func (c *Component) WorkSessionStartRoutes() {
	c.host.Handle("GET /api/v1/machines/{mid}/launchers/{name}/start-options", c.workSessionStartOptions)
}
