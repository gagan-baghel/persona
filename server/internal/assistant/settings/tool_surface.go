package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const ToolSurfaceKey = "assistant.sota_tool_surface"

var ErrToolSurfaceChanged = errors.New("compact tool surface changed")
var ErrToolSurfaceFile = errors.New("compact tool surface controlled by manager.json")

// ResolveToolSurface projects the saved choice and the active setting. An explicit file value takes precedence;
// channelOn says the feature channel turns sota_tool_surface on, which makes the unsaved default compact.
func ResolveToolSurface(saved, file assistantwire.ToolSurfaceMode, loadAll, channelOn bool) assistantwire.ToolSurfaceStatus {
	source := assistantwire.ToolSurfaceSettings
	if !saved.Valid() {
		saved, source = assistantwire.ToolSurfaceLegacy, assistantwire.ToolSurfaceDefault
	}
	out := assistantwire.ToolSurfaceStatus{
		ConfiguredMode: saved, EffectiveMode: saved, Source: source, FileMode: file, IncludesDirections: true,
	}
	// Unsaved, the feature channel decides the default (sota_tool_surface, #35758): compact where it turns it on.
	if source == assistantwire.ToolSurfaceDefault && channelOn {
		out.EffectiveMode = assistantwire.ToolSurfaceCompact
	}
	if file.Valid() {
		out.EffectiveMode, out.Source = file, assistantwire.ToolSurfaceFile
	}
	if loadAll && out.EffectiveMode == assistantwire.ToolSurfaceCompact {
		out.EffectiveMode, out.Source = assistantwire.ToolSurfaceLegacy, assistantwire.ToolSurfaceLoadAll
	}
	return out
}

func CheckToolSurfaceUpdate(saved, file assistantwire.ToolSurfaceMode, update assistantwire.ToolSurfaceUpdate) error {
	if !update.Valid() {
		return i18n.Err("assistant-capabilities.tool_surface_invalid")
	}
	status := ResolveToolSurface(saved, file, false, false)
	if status.FileMode.Valid() {
		return ErrToolSurfaceFile
	}
	if status.ConfiguredMode != update.ExpectedMode {
		return ErrToolSurfaceChanged
	}
	return nil
}

type ToolSurfaceHost interface {
	ToolSurfaceStatus(context.Context) assistantwire.ToolSurfaceStatus
	UpdateToolSurface(context.Context, assistantwire.ToolSurfaceUpdate) (assistantwire.ToolSurfaceStatus, error)
}

func decodeToolSurfaceUpdate(r io.Reader) (assistantwire.ToolSurfaceUpdate, error) {
	var in assistantwire.ToolSurfaceUpdate
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(json.RawMessage)) != io.EOF || !in.Valid() {
		return in, i18n.Err("assistant-capabilities.tool_surface_invalid")
	}
	return in, nil
}

func ToolSurfaceRoutes(handle func(string, http.HandlerFunc), host ToolSurfaceHost) {
	owner := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !requestrole.Full(r) {
				apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-capabilities.owner_only"))
				return
			}
			next(w, r)
		}
	}
	handle(assistantwire.RouteToolSurface, owner(func(w http.ResponseWriter, r *http.Request) {
		apierr.WriteJSON(w, host.ToolSurfaceStatus(r.Context()))
	}))
	handle(assistantwire.RouteSetToolSurface, owner(func(w http.ResponseWriter, r *http.Request) {
		in, err := decodeToolSurfaceUpdate(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		out, err := host.UpdateToolSurface(r.Context(), in)
		switch {
		case errors.Is(err, ErrToolSurfaceFile):
			apierr.WriteCode(w, http.StatusConflict, "tool_surface_file_override", i18n.Err("assistant-capabilities.tool_surface_file"))
		case errors.Is(err, ErrToolSurfaceChanged):
			apierr.WriteCode(w, http.StatusConflict, "tool_surface_changed", i18n.Err("assistant-capabilities.tool_surface_changed"))
		case err != nil:
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-capabilities.unavailable"))
		default:
			apierr.WriteJSON(w, out)
		}
	}))
}

// SetToolSurface prepares an owner-confirmed change. Restore requests carry the previous commit as their precondition.
func SetToolSurface(ctx context.Context, raw json.RawMessage, host ToolSurfaceHost) (string, func(i18n.Lang) string, func(context.Context) (string, error), error) {
	status := host.ToolSurfaceStatus(ctx)
	if status.FileMode.Valid() {
		return "", nil, nil, i18n.Err("assistant-capabilities.tool_surface_file")
	}
	in := assistantwire.ToolSurfaceUpdate{ExpectedMode: status.ConfiguredMode}
	if err := json.Unmarshal(raw, &in.Mode); err != nil || !in.Mode.Valid() {
		var err error
		in, err = decodeToolSurfaceUpdate(bytes.NewReader(raw))
		if err != nil {
			return "", nil, nil, err
		}
	}
	if err := CheckToolSurfaceUpdate(status.ConfiguredMode, status.FileMode, in); errors.Is(err, ErrToolSurfaceChanged) {
		return "", nil, nil, i18n.Err("assistant-capabilities.tool_surface_changed")
	} else if err != nil {
		return "", nil, nil, err
	}
	if in.Mode == in.ExpectedMode {
		return "assistant.sota_tool_surface is unchanged", nil, nil, nil
	}
	card := func(l i18n.Lang) string {
		mode := "assistant-settings_tool.off"
		if in.Mode == assistantwire.ToolSurfaceCompact {
			mode = "assistant-settings_tool.on"
		}
		return i18n.T(l, "assistant-capabilities.tool_surface_confirm", i18n.Args{"mode": i18n.T(l, mode)})
	}
	apply := func(ctx context.Context) (string, error) {
		out, err := host.UpdateToolSurface(ctx, in)
		if errors.Is(err, ErrToolSurfaceFile) {
			return "", i18n.Err("assistant-capabilities.tool_surface_file")
		}
		if errors.Is(err, ErrToolSurfaceChanged) {
			return "", i18n.Err("assistant-capabilities.tool_surface_changed")
		}
		if err != nil {
			return "", err
		}
		payload := map[string]any{"status": out, "reversible": true, "restore": map[string]any{
			"action": "set", "key": ToolSurfaceKey, "value": assistantwire.ToolSurfaceUpdate{Mode: in.ExpectedMode, ExpectedMode: in.Mode},
		}}
		raw, err := json.Marshal(payload)
		return string(raw), err
	}
	return "", card, apply, nil
}
