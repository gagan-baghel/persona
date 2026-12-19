package extmgr

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func (h *Manager) staticCustomizationRoutes(api *http.ServeMux) {
	api.HandleFunc(extwire.RouteThemeTokens, h.getThemeTokens)
	api.HandleFunc(extwire.RouteWebSurfaces, h.getWebSurfaces)
	api.HandleFunc(extwire.RouteWebSurfacePayload, h.getWebSurfacePayload)
}

func (h *Manager) getThemeTokens(w http.ResponseWriter, _ *http.Request) {
	out := extwire.ThemeTokensResponse{Themes: []extwire.ThemeTokenView{}}
	h.extensions.declared(func(p *extension.Extension) {
		for _, item := range p.Manifest.Themes() {
			if item.Tokens != nil {
				out.Themes = append(out.Themes, extwire.ThemeTokenView{
					Extension: p.Record.ID, ExtensionName: p.Full.Name, ID: extwire.ThemeTokenID(item.ID), Name: item.Name, Tokens: *item.Tokens,
				})
			}
		}
	})
	writeJSON(w, out)
}

func (h *Manager) getWebSurfaces(w http.ResponseWriter, _ *http.Request) {
	out := extwire.WebSurfacesResponse{WebSurfaces: []extwire.WebSurfaceView{}}
	h.extensions.declared(func(p *extension.Extension) {
		if p.Dir == "" {
			return
		}
		for _, item := range p.Manifest.WebSurfaces() {
			if err := extension.CheckWebSurfaceFiles(item, p.Dir); err == nil {
				out.WebSurfaces = append(out.WebSurfaces, extwire.WebSurfaceView{
					Extension: p.Record.ID, ExtensionName: p.Full.Name, ID: item.ID, Name: item.Name,
					Description: item.Description, Version: extwire.WebSurfaceContractVersion,
				})
			}
		}
	})
	writeJSON(w, out)
}

func (h *Manager) getWebSurfacePayload(w http.ResponseWriter, r *http.Request) {
	if h.extensions == nil {
		http.NotFound(w, r)
		return
	}
	p := h.extensions.reg.Snapshot(r.PathValue("id"))
	if p == nil || !p.Record.Enabled || p.Problem != "" || p.Dir == "" {
		http.NotFound(w, r)
		return
	}
	for _, item := range p.Manifest.WebSurfaces() {
		if string(item.ID) != r.PathValue("surface") {
			continue
		}
		payload, err := extension.ReadWebSurfacePayload(item, p.Dir)
		if err != nil {
			break
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		writeJSON(w, payload)
		return
	}
	http.NotFound(w, r)
}
