package assistant

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/integrationcatalog"
	"github.com/nwverse/persona/server/internal/assistant/modruntime"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (s *Service) capabilityCatalogRoutes() {
	s.handle(assistantwire.CapabilitiesCatalogRoute, s.readCapabilities)
	s.handle(assistantwire.CapabilitiesDetailRoute, s.readCapabilities)
}

func (s *Service) readCapabilities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	kind := assistantwire.CapabilityKind(r.PathValue("kind"))
	if kind == "" && legacyGuestCapabilities(r) {
		if s.settingsTarget(w, r, false) {
			apierr.WriteJSON(w, map[string]bool{"guest_conversations": true})
		}
		return
	}
	if !fullRole(r) {
		apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
		return
	}
	if !s.settingsTarget(w, r, false) {
		return
	}
	detail := kind != ""
	if detail && !kind.Valid() {
		apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
		return
	}
	lang := i18n.FromRequest(r)
	if query := strings.TrimSpace(r.URL.Query().Get("lang")); query != "" {
		lang = i18n.Resolve(query)
	} else if lang == "" && s.hub != nil {
		lang = s.botLang(r.Context())
	}
	lang = lang.Or(i18n.Default)
	ctx, cancel := context.WithTimeout(i18n.With(r.Context(), lang), integrationReadTimeout)
	defer cancel()
	sw, err := settings.ReadModuleSwitch(ctx, s.store())
	if err != nil {
		writeCapabilityUnavailable(w)
		return
	}
	snapshot := s.moduleRuntime.For(ctx)
	off := sw.OffFor(settings.ModuleOptIns(snapshot.Kernel().OptIn()))
	reads := s.integrationReader(true)
	reads.load(ctx, integrationcatalog.CollectionReads|integrationcatalog.ReadServiceStatus)
	catalog := integrationcatalog.NewCapabilities(reads.manager, reads.input.snapshot(), capabilityModules(snapshot, off), off, lang)
	if !detail {
		if catalog.Incomplete() {
			writeCapabilityUnavailable(w)
			return
		}
		apierr.WriteJSON(w, catalog.Catalog())
		return
	}
	key := integrationcatalog.Resource(assistantwire.IntegrationKind(kind), assistantwire.IntegrationResourceID(r.PathValue("id")))
	if root, ok := catalog.Root(key); ok {
		var groups []string
		var configErr error
		if catalog.ConfigurationAvailable(root) {
			groups, configErr = reads.configuration(ctx, root)
		}
		apierr.WriteJSON(w, catalog.Detail(root, groups, configErr))
		return
	}
	if catalog.MissingSourceFailed(key) {
		writeCapabilityUnavailable(w)
		return
	}
	apierr.Write(w, http.StatusNotFound, errors.New(http.StatusText(http.StatusNotFound)))
}

func writeCapabilityUnavailable(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusServiceUnavailable, "unavailable", errors.New(http.StatusText(http.StatusServiceUnavailable)))
}

func capabilityModules(snapshot *modruntime.Snapshot, off []string) []integrationcatalog.ModuleState {
	modules := snapshot.Kernel()
	manifests := modules.Manifests()
	out := make([]integrationcatalog.ModuleState, 0, len(manifests))
	for _, manifest := range manifests {
		id := manifest.ID
		out = append(out, integrationcatalog.NewModuleState(manifest, !slices.Contains(off, id), modules.Loaded(id),
			snapshot.SwitchedOff(id), modules.Rejected(id)))
	}
	return out
}

// legacyGuestCapabilities confines the pre-catalog probe to the scoped roles it was published for.
func legacyGuestCapabilities(r *http.Request) bool {
	role := r.Header.Get(RoleHeader)
	return role == roleExtension || role == "readonly"
}
