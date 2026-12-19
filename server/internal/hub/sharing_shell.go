package hub

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
)

// sharing returns the lazily-built stateful sharing takeover service. The Host
// adapter is stateless over *Hub; the service owns the moved sharing-site
// atomic pointer. Tests construct a bare Hub and call forwarders directly, so
// the service is created on first use with a host bound to that same Hub.
// Publication is atomic because the mesh view loop and the HTTP router can
// first reach the forwarders concurrently.
func (h *Hub) sharing() *publicshare.Sharing {
	if s := h.sharingService.Load(); s != nil {
		return s
	}
	s := publicshare.NewSharing(sharingHost{h: h})
	if h.sharingService.CompareAndSwap(nil, s) {
		return s
	}
	return h.sharingService.Load()
}

// publicSharePrefix stays as the root wire-path alias used by the route
// dispatchers and error summaries; it is the same prefix the package owns.
const publicSharePrefix = publicshare.AgentSharePrefix

// Sharing-site DTO aliases keep the root wire type names stable for the
// package-hub white-box suite.
type sharingSiteView = publicshare.SiteView

// shareTransportError stays a root method because error_reports.go and
// peer_http.go call it outside the takeover; it renders through the moved
// localization/error mapping.
func (h *Hub) shareTransportError(w http.ResponseWriter, r *http.Request, status int, code string) {
	h.sharing().ShareTransportError(w, r, status, code)
}

func (h *Hub) shareManagerState(id string) (connected, capable bool) {
	return h.sharing().ShareManagerState(id)
}
func (h *Hub) shareManagerCapable(id string) bool {
	return h.sharing().ShareManagerCapable(id)
}

func (h *Hub) publicShareBuildExists() bool { return h.sharing().PublicShareBuildExists() }
func (h *Hub) sharingOrigin() string        { return h.sharing().SharingOrigin() }
func (h *Hub) sharingOriginTarget() (string, string, bool) {
	return h.sharing().SharingOriginTarget()
}
func (h *Hub) sharingDispatchTarget() (string, bool) {
	return h.sharing().SharingDispatchTarget()
}
func (h *Hub) matchesSameOriginShareHost(r *http.Request, origin string) bool {
	return h.sharing().MatchesSameOriginShareHost(r, origin)
}
func (h *Hub) sharingOriginConflicts(origin string) bool {
	return sharingHost{h: h}.OriginConflict(origin)
}

func (h *Hub) localPublicShareOrigins() []string { return h.sharing().LocalPublicShareOrigins() }
func (h *Hub) defaultSharingOrigin() string      { return h.sharing().DefaultSharingOrigin() }
func (h *Hub) configuredSharingOrigin() (string, string) {
	return h.sharing().ConfiguredSharingOrigin()
}
func (h *Hub) appOrigins(r *http.Request) []string {
	return h.sharing().AppOrigins(r)
}
func (h *Hub) isAppOrigin(origin string, r *http.Request) bool {
	return h.sharing().IsAppOrigin(origin, r)
}
func (h *Hub) checkSharingSite(raw string, r *http.Request) (string, string) {
	return h.sharing().CheckSharingSite(raw, r)
}
func (h *Hub) sharingSiteEditor(ctx context.Context, r *http.Request, enroll bool) (bool, string) {
	return h.sharing().SharingSiteEditor(ctx, r, enroll)
}
func (h *Hub) sharingSiteView(ctx context.Context, r *http.Request) sharingSiteView {
	return h.sharing().SharingSiteView(ctx, r)
}
func (h *Hub) loadSharingSite(ctx context.Context) { h.sharing().LoadSharingSite(ctx) }

func (h *Hub) sharingRoutes(api *http.ServeMux) { h.sharing().SharingRoutes(api) }

// The sharing-site literals are registered in the root package (not via the
// subpackage registrar) so the hub route-inventory and route-scope guards keep
// reading the frozen patterns; the handlers themselves live in publicshare.
func (h *Hub) sharingSiteRoutes(api *http.ServeMux) {
	svc := h.sharing()
	api.HandleFunc("GET /api/v1/sharing/site", svc.SiteGet)
	api.HandleFunc("PUT /api/v1/sharing/site", svc.SitePut)
}

// Admin session routes keep their literal registrations in root. The two
// per-session patterns are registered by ranging the same composite literal as
// the original sharing_http.go: the route-scope inventory only enumerates direct
// HandleFunc literals, while the architecture route guard expands this list, so
// the frozen route baselines stay byte-identical.
func (h *Hub) adminShareRoutes(mux *http.ServeMux) {
	svc := h.sharing()
	mux.HandleFunc("GET /api/v1/admin/sessions", svc.AdminSessions)
	for _, pattern := range []string{"GET /api/v1/admin/sessions/{mid}/{sid}/ownership-inspection", "POST /api/v1/admin/sessions/{mid}/{sid}/owner"} {
		mux.HandleFunc(pattern, svc.AdminSessionOwner)
	}
}

// Manager-owner and admin-share revoke routes keep their literal registrations
// in root (the route guards read root AST literals); the handlers come from the
// publicshare takeover's handler map.
func (h *Hub) adminAssistantShareRoutes(mux *http.ServeMux) {
	handlers := h.sharing().AdminAssistantHandlers()
	mux.HandleFunc("GET /api/v1/admin/managers/{id}/owner", handlers["GET /api/v1/admin/managers/{id}/owner"])
	mux.HandleFunc("PUT /api/v1/admin/managers/{id}/owner", handlers["PUT /api/v1/admin/managers/{id}/owner"])
	mux.HandleFunc("DELETE /api/v1/admin/managers/{id}/owner", handlers["DELETE /api/v1/admin/managers/{id}/owner"])
	mux.HandleFunc("DELETE /api/v1/admin/shares/{share_id}", handlers["DELETE /api/v1/admin/shares/{share_id}"])
}

func (h *Hub) centerSharing(next http.Handler) http.Handler {
	return h.sharing().CenterSharing(next)
}
func (h *Hub) sharingDispatcher(next http.Handler) http.Handler {
	return h.sharing().SharingDispatcher(next)
}
func (h *Hub) forwardShareManagement(w http.ResponseWriter, r *http.Request) {
	h.sharing().ForwardShareManagement(w, r)
}
func (h *Hub) forwardSharePublic(w http.ResponseWriter, r *http.Request) {
	h.sharing().ForwardSharePublic(w, r)
}
func (h *Hub) serveShareRequest(w http.ResponseWriter, r *http.Request, embedded fs.FS, useAppIcons bool) {
	h.sharing().ServeShareRequest(w, r, embedded, useAppIcons)
}

func (h *Hub) enrollOnFirstShare(ctx context.Context, r *http.Request, tokenHash string) bool {
	return h.sharing().EnrollOnFirstShare(ctx, r, tokenHash)
}
func (h *Hub) isAssistantSession(machine, session string) bool {
	return h.sharing().IsAssistantSession(machine, session)
}
func (h *Hub) isRegisteredManager(ctx context.Context, id string) bool {
	return h.sharing().IsRegisteredManager(ctx, id)
}
func (h *Hub) adminOverviewManagers(ctx context.Context, issuer string, labelBySub map[string]string) []adminOwnerManager {
	in := h.sharing().AdminOverviewManagers(ctx, issuer, labelBySub)
	out := make([]adminOwnerManager, 0, len(in))
	for _, m := range in {
		out = append(out, adminOwnerManager{
			ID:              m.ID,
			Name:            m.Name,
			Online:          m.Online,
			SharingCapable:  m.SharingCapable,
			OwnerSubject:    m.OwnerSubject,
			OwnerLabel:      m.OwnerLabel,
			BindingRevision: m.BindingRevision,
			BoundAt:         m.BoundAt,
			AutoBound:       m.AutoBound,
		})
	}
	return out
}
func (h *Hub) notifyShareRevokedByAdmin(ctx context.Context, ms managerOwnerStore, ownerSubject, targetKind, shareID, sessionTitle, machineID, sessionID, reason string) int {
	return h.sharing().NotifyShareRevokedByAdmin(ctx, ms, ownerSubject, targetKind, shareID, sessionTitle, machineID, sessionID, reason)
}
func (h *Hub) retireShareMachine(ctx context.Context, id string) error {
	return h.sharing().RetireShareMachine(ctx, id)
}

// --- root-owned store capability interfaces and accessors ---
//
// These remain in the root because devices_handover.go, devices_calls.go,
// sharing_delegation.go and the package-hub fake stores type-assert against
// them. The publicshare port declares the same method sets; the adapter maps
// the root accessors to it.

type shareRoutingStore interface {
	ShareRouting(ctx context.Context, issuer, machine, manager string) (db.ShareRoute, error)
	RetireShareMachine(ctx context.Context, issuer, machine string) error
	ShareManagerByHandle(ctx context.Context, handle []byte) (string, error)
	VerifyShareAuthority(ctx context.Context, manager string, authority devicewire.ShareAuthority) error
}

type managerShareHandleStore interface {
	EnsureManagerShareHandle(ctx context.Context, manager string) ([]byte, error)
}

type managerOwnerStore interface {
	ManagerOwnerBindings(ctx context.Context, issuer string) ([]db.ManagerOwnerBinding, error)
	ManagerOwnerBindingByID(ctx context.Context, issuer, managerID string) (*db.ManagerOwnerBinding, error)
	VerifyManagerOwnerBinding(ctx context.Context, issuer, managerID, subject string) (int64, bool, error)
	BindManagerOwner(ctx context.Context, issuer, managerID, subject, admin, reason string, expected int64) (db.ManagerOwnerBinding, error)
	UnbindManagerOwner(ctx context.Context, issuer, managerID, admin, reason string, expected int64) (db.ManagerOwnerBinding, error)
	OwnerSubjectActiveCredentials(ctx context.Context, issuer, subject string) ([]string, error)
}

type managerOwnerAutoBindStore interface {
	EnsureSingleOwnerBuiltinManagerBinding(ctx context.Context, issuer, managerID string) (*db.ManagerOwnerBinding, error)
}

type firstShareEnrollStore interface {
	AutoEnrollFirstShareDevice(ctx context.Context, issuer, hash, defaultLabel string) (*db.OwnerFirstShareEnrollment, error)
}

func (h *Hub) shareRoutingStore() shareRoutingStore {
	s, _ := h.store.(shareRoutingStore)
	return s
}
func (h *Hub) managerShareHandleStore() managerShareHandleStore {
	s, _ := h.store.(managerShareHandleStore)
	return s
}
func (h *Hub) managerOwnerStore() managerOwnerStore {
	s, _ := h.store.(managerOwnerStore)
	return s
}
func (h *Hub) firstShareEnrollStore() firstShareEnrollStore {
	s, _ := h.store.(firstShareEnrollStore)
	return s
}
