package hub

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
)

type adminManagerView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Online   bool       `json:"online"`
	Default  bool       `json:"default,omitempty"`
	Builtin  bool       `json:"builtin,omitempty"`
	Host     string     `json:"host,omitempty"`
	Version  string     `json:"version,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
}

type adminManagersView struct {
	Managers []adminManagerView `json:"managers"`
	Default  string             `json:"default"`
}

func (h *Hub) getAdminManagers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	def := h.defaultOwner(ctx)
	list, err := h.adminManagerList(ctx, def)
	if writeClientClosedRequest(w, r) {
		return
	}
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	managers := make([]adminManagerView, len(list))
	for i, m := range list {
		managers[i] = adminManagerView{
			ID: m.ID, Name: m.Name, Online: m.Online, Default: m.ID == def, Builtin: m.Builtin,
			Host: m.Host, Version: m.Version, LastSeen: m.LastSeen,
		}
	}
	writeJSON(w, adminManagersView{Managers: managers, Default: def})
}

func (h *Hub) adminManagerList(ctx context.Context, def string) ([]managerInfo, error) {
	if h.managerStore() != nil {
		return h.managerList(ctx)
	}
	// Without a manager store, the hub knows the connected managers and the assistant it starts itself.
	const builtinID = assistantwire.AssistantID
	lang := h.contextLang(ctx)
	var list []managerInfo
	hasBuiltin := false
	for _, p := range h.busRoster() {
		if p.Role != bus.RoleManager {
			continue
		}
		builtin := h.builtinManager(p.ID)
		hasBuiltin = hasBuiltin || builtin
		list = append(list, managerInfo{
			ID: p.ID, Name: managerDisplayName(lang, builtin, p.Name, false), Online: true,
			Default: p.ID == def, Builtin: builtin, Host: p.Host, Version: p.Version,
		})
	}
	if !hasBuiltin && h.builtinManager(builtinID) {
		list = append(list, managerInfo{
			ID: builtinID, Name: managerDisplayName(lang, true, defaultBuiltinMgrName, false), Default: builtinID == def, Builtin: true,
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Default != list[j].Default {
			return list[i].Default
		}
		return list[i].Name < list[j].Name
	})
	return list, nil
}
