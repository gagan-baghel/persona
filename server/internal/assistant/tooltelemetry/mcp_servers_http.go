package tooltelemetry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func fullCapabilityOnly(next http.HandlerFunc) http.HandlerFunc {
	return ownerOnly(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(assistantwire.ExtensionHeader) != "" {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-capabilities.owner_only"))
			return
		}
		next(w, r)
	})
}

// MCPServerRoutes manages custom MCP configuration alongside pin choices for extension contributions.
func (c *Component) MCPServerRoutes(handle func(string, http.HandlerFunc), extensions func(context.Context) ([]proto.AssistantMCPServer, error),
	seal, open func(string) (string, error)) {
	handle(assistantwire.RouteCapabilityMCPServers, fullCapabilityOnly(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		raw, err := c.readMCPServers(ctx)
		if err != nil {
			c.mcpSettingsUnavailable(w)
			return
		}
		state, err := decodeMCPServers(raw)
		if err != nil {
			c.mcpSettingsUnavailable(w)
			return
		}
		catalog, err := extensions(ctx)
		pins, _ := c.readPins(ctx)
		apierr.WriteJSON(w, state.public(catalog, err == nil, pins))
	}))
	handle(assistantwire.RouteSetCapabilityMCPServer, fullCapabilityOnly(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var in assistantwire.MCPServerUpdate
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
			apierr.Write(w, http.StatusBadRequest, errMCPServerInput)
			return
		}
		catalog, catalogErr := extensions(ctx)
		if catalogErr != nil && in.Source == assistantwire.MCPServerExtension {
			c.mcpSettingsUnavailable(w)
			return
		}
		if !validMCPUpdate(in, catalog) {
			apierr.Write(w, http.StatusBadRequest, errMCPServerInput)
			return
		}
		state, err := c.updateMCPServer(ctx, in, catalog, seal, open)
		switch {
		case errors.Is(err, errMCPServerInput):
			apierr.Write(w, http.StatusBadRequest, errMCPServerInput)
		case err != nil:
			c.mcpSettingsUnavailable(w)
		default:
			pins, _ := c.readPins(ctx)
			apierr.WriteJSON(w, state.public(catalog, catalogErr == nil, pins))
		}
	}))
}

func (c *Component) mcpSettingsUnavailable(w http.ResponseWriter) {
	// Database or decoder errors can include input fields. Keep the public and log messages independent of them.
	c.logf("assistant: MCP settings unavailable")
	apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-capabilities.unavailable"))
}
