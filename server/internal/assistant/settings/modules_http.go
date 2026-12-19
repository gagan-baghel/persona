package settings

import (
	"errors"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (changes *ModuleChanges) Routes(register func(string, http.HandlerFunc), manager func() string, host moduleSwitchHost) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		changes.serve(w, r, manager(), host)
	}
	register(assistantwire.RouteGetModules, handler)
	register(assistantwire.RoutePutModules, handler)
}

func (changes *ModuleChanges) serve(w http.ResponseWriter, r *http.Request, manager string, host moduleSwitchHost) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-profile.module_switch_owner"))
		return
	}
	write := r.Method == http.MethodPut
	if !RequireManager(w, r, manager, write) {
		return
	}
	ctx := r.Context()
	snapshot := host.ModuleSnapshot(ctx)
	var sw ModuleSwitch
	var err error
	if write {
		var in assistantwire.ModuleSwitchUpdate
		if !apierr.ReadAdminJSON(w, r, &in) {
			return
		}
		if in.Module == "" || !in.State.Valid() {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-profile.module_switch_request"))
			return
		}
		modules := snapshot.Kernel()
		optIn := ModuleOptIns(modules.OptIn())
		if err := ValidateModuleSwitchID(modules, in.Module, optIn); err != nil {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-profile.module_switch_unknown", i18n.Args{"id": in.Module}))
			return
		}
		sw, err = changes.PatchAs(ctx, host.Store(), in, slices.Contains(optIn, in.Module), r.Header.Get(assistantwire.DeviceIDHeader))
		snapshot = host.CurrentModuleSnapshot()
	} else {
		sw, err = ReadModuleSwitch(ctx, host.Store())
	}
	if errors.Is(err, ErrModuleSwitchUnavailable) {
		apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-profile.module_switch_unavailable"))
		return
	}
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	view := snapshot.SwitchView(sw)
	// Individual failures stay in view.Unavailable so a successful PUT can
	// return its receipt even when another installation cannot be read.
	if err := changes.ProjectAliases(ctx, &view); err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-profile.module_switch_unavailable"))
		return
	}
	apierr.WriteJSON(w, view)
}
