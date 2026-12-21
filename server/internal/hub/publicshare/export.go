package publicshare

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// Exported facade used by the root hub's thin same-name forwarders and by the
// package-hub white-box tests that drive the takeover through *Hub. Each method
// is the moved implementation under its original root name.

func (s *Sharing) CaptureHumanSubmission(r *http.Request, text string) *http.Request {
	return s.captureHumanSubmission(r, text)
}
func (s *Sharing) CaptureOwnerAnswer(r *http.Request) *http.Request {
	return s.captureOwnerAnswer(r)
}
func (s *Sharing) ForwardShareManagement(w http.ResponseWriter, r *http.Request) {
	s.forwardShareManagement(w, r)
}
func (s *Sharing) ForwardSharePublic(w http.ResponseWriter, r *http.Request) {
	s.forwardSharePublic(w, r)
}
func (s *Sharing) ShareTransportError(w http.ResponseWriter, r *http.Request, status int, code string) {
	s.shareTransportError(w, r, status, code)
}
func (s *Sharing) ShareRelay(w http.ResponseWriter, r *http.Request, id string, c devicewire.Caller, a *devicewire.ShareAuthority, aa *devicewire.AssistantShareAuthority, body []byte, public bool) {
	s.shareRelay(w, r, id, c, a, aa, body, public)
}
func (s *Sharing) SharingDispatcher(next http.Handler) http.Handler {
	return s.sharingDispatcher(next)
}
func (s *Sharing) CenterSharing(next http.Handler) http.Handler { return s.centerSharing(next) }
func (s *Sharing) SharingRoutes(api *http.ServeMux)             { s.sharingRoutes(api) }
func (s *Sharing) SharingSiteRoutes(api *http.ServeMux)         { s.sharingSiteRoutes(api) }
func (s *Sharing) LoadSharingSite(ctx context.Context)          { s.loadSharingSite(ctx) }
func (s *Sharing) SharingSiteView(ctx context.Context, r *http.Request) SiteView {
	return s.sharingSiteView(ctx, r)
}
func (s *Sharing) SharingOriginTarget() (string, string, bool) { return s.sharingOriginTarget() }
func (s *Sharing) CheckSharingSite(raw string, r *http.Request) (string, string) {
	return s.checkSharingSite(raw, r)
}
func (s *Sharing) SharingSiteEditor(ctx context.Context, r *http.Request, enroll bool) (bool, string) {
	return s.sharingSiteEditor(ctx, r, enroll)
}
func (s *Sharing) SharingOrigin() string                 { return s.sharingOrigin() }
func (s *Sharing) PublicShareBuildExists() bool          { return s.publicShareBuildExists() }
func (s *Sharing) SharingDispatchTarget() (string, bool) { return s.sharingDispatchTarget() }
func (s *Sharing) MatchesSameOriginShareHost(r *http.Request, origin string) bool {
	return s.matchesSameOriginShareHost(r, origin)
}
func (s *Sharing) DefaultSharingOrigin() string      { return s.defaultSharingOrigin() }
func (s *Sharing) LocalPublicShareOrigins() []string { return s.localPublicShareOrigins() }
func (s *Sharing) ConfiguredSharingOrigin() (string, string) {
	return s.configuredSharingOrigin()
}
func (s *Sharing) ShareManagerState(id string) (bool, bool) { return s.shareManagerState(id) }
func (s *Sharing) ShareManagerCapable(id string) bool       { return s.shareManagerCapable(id) }
func (s *Sharing) IsAssistantSession(machine, session string) bool {
	return s.isAssistantSession(machine, session)
}
func (s *Sharing) EnrollOnFirstShare(ctx context.Context, r *http.Request, tokenHash string) bool {
	return s.enrollOnFirstShare(ctx, r, tokenHash)
}
func (s *Sharing) IsRegisteredManager(ctx context.Context, id string) bool {
	return s.isRegisteredManager(ctx, id)
}
func (s *Sharing) AdminOverviewManagers(ctx context.Context, issuer string, labels map[string]string) []AdminOwnerManager {
	return s.adminOverviewManagers(ctx, issuer, labels)
}

// NotifyShareRevokedByAdmin is the typed revoke notifier used by the root
// owner-subjects overview path.
func (s *Sharing) NotifyShareRevokedByAdmin(ctx context.Context, ms ManagerOwnerStore, ownerSubject, targetKind, shareID, sessionTitle, machineID, sessionID, reason string) int {
	return s.notifyShareRevokedByAdmin(ctx, ms, ownerSubject, targetKind, shareID, sessionTitle, machineID, sessionID, reason)
}

// RetireShareMachine forwards the authority retirement.
func (s *Sharing) RetireShareMachine(ctx context.Context, id string) error {
	return s.retireShareMachine(ctx, id)
}

// ServeShareRequest renders the share viewer/API surface.
func (s *Sharing) ServeShareRequest(w http.ResponseWriter, r *http.Request, embedded fs.FS, useAppIcons bool) {
	s.serveShareRequest(w, r, embedded, useAppIcons)
}

// AppOrigins returns the origins this hub's app answers at.
func (s *Sharing) AppOrigins(r *http.Request) []string { return s.appOrigins(r) }

// IsAppOrigin reports whether origin is one of the hub's app origins.
func (s *Sharing) IsAppOrigin(origin string, r *http.Request) bool {
	return s.isAppOrigin(origin, r)
}
