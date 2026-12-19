package hub

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/publicshare"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Conversation and Agent session share links use the hub's own public address by default so sharing works out of the
// box on a newly installed single-owner hub (#26752; docs/server/agent-sharing.md, "Deployment and transport").
// A separate sharing origin is optional hardening: hub.json's sharing.public_origin wins when set; otherwise the owner
// can set a custom address (or an internet address behind a reverse proxy) in Postgres (settings sharing_site) from
// the app in one step (#26515), applied at once with no restart.

const sharingSiteSetting = "sharing_site"

type sharingSiteRecord struct {
	Origin string `json:"origin"`
	// SameOrigin records that the address shares the hub's own app origin (for example when filling in a
	// reverse-proxy address for a hub whose configured public_url is private), so non-share routes keep serving
	// the app instead of returning 404.
	SameOrigin bool      `json:"same_origin,omitempty"`
	SetAt      time.Time `json:"set_at"`
	// SetBy is the credential that set it, for the record; never shown to other clients.
	SetBy string `json:"set_by,omitempty"`
}

type sharingSiteValue struct {
	origin     string
	sameOrigin bool
}

// sharingSiteState holds the web-set origin, canonical, or nil.
type sharingSiteState struct {
	value atomic.Pointer[sharingSiteValue]
}

// firstShareEnrollStore lets the owner of a single-owner hub share from their own device on first use.
type firstShareEnrollStore interface {
	AutoEnrollFirstShareDevice(ctx context.Context, issuer, hash, defaultLabel string) (*db.OwnerFirstShareEnrollment, error)
}

func (h *Hub) firstShareEnrollStore() firstShareEnrollStore {
	s, _ := h.store.(firstShareEnrollStore)
	return s
}

// enrollOnFirstShare binds the caller's credential to the hub's sole owner (creating the owner with a default name on
// a hub that has none) when the hub has at most one owner. Hubs with two or more owners, member hubs and credentials
// that can never share are left alone: their devices still need an administrator (Hub Admin › Devices).
func (h *Hub) enrollOnFirstShare(ctx context.Context, r *http.Request, tokenHash string) bool {
	if h.isMember() {
		return false
	}
	s := h.firstShareEnrollStore()
	if s == nil || tokenHash == "" {
		return false
	}
	label := i18n.T(h.requestLang(r), "sharing.default_owner_name")
	res, err := s.AutoEnrollFirstShareDevice(ctx, h.hubID(), tokenHash, label)
	if err != nil {
		h.logf("sharing: first-share enrollment: %v", err)
		return false
	}
	if res == nil {
		return false
	}
	if res.CreatedSubject {
		h.logf("sharing: device %s shared first on this hub; it is now the owner's (audited)", res.Binding.CredentialID)
	} else {
		h.logf("sharing: device %s joined the hub's owner on its first share (audited)", res.Binding.CredentialID)
	}
	return true
}

// loadSharingSite reads the web-set sharing site at start; one that no longer passes the checks (hub.json changed
// under it) is ignored and logged, so the hub still starts.
func (h *Hub) loadSharingSite(ctx context.Context) {
	if h.store == nil {
		return
	}
	var rec sharingSiteRecord
	ok, err := h.store.Setting(ctx, sharingSiteSetting, &rec)
	if err != nil || !ok || rec.Origin == "" {
		if err != nil {
			h.logf("sharing site: %v", err)
		}
		return
	}
	origin, code := h.checkSharingSite(rec.Origin, nil)
	if code != "" {
		h.logf("sharing site %q set in the app is not used (%s); set it again in Settings", rec.Origin, code)
		return
	}
	h.shareSite.value.Store(&sharingSiteValue{
		origin:     origin,
		sameOrigin: rec.SameOrigin || h.isAppOrigin(origin, nil),
	})
}

// localPublicShareOrigins returns this hub's explicitly configured internet-reachable origins (public_url and
// public.advertise, never unmanaged interface IPv6 addresses).
func (h *Hub) localPublicShareOrigins() []string {
	if h.cfg == nil || h.cfg.Security.PrivateNetworkOnly {
		return nil
	}
	scheme, port := "http", 0
	if tlsPort, _ := h.tlsPin(); tlsPort != 0 {
		scheme, port = "https", tlsPort
	} else if _, p, err := net.SplitHostPort(strings.TrimSpace(h.cfg.Public.TLSListen)); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
			scheme, port = "https", n
		}
	} else if _, p, err := net.SplitHostPort(strings.TrimSpace(h.cfg.Listen)); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
			port = n
		}
	}
	var out []string
	add := func(origin string) {
		if publicshare.IsPublicOrigin(origin) && !slices.Contains(out, origin) {
			out = append(out, origin)
		}
	}
	add(publicshare.PublicURLOrigin(h.cfg.PublicURL))
	for _, raw := range h.cfg.Public.Advertise {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "://") {
			add(publicshare.PublicURLOrigin(raw))
			continue
		}
		if port > 0 {
			if ep, ok := configuredEndpoint(raw, scheme, port, time.Time{}); ok {
				add(publicshare.CanonicalOrigin(ep.URL))
			}
		} else {
			add(publicshare.PublicURLOrigin(scheme + "://" + raw))
		}
	}
	return out
}

func (h *Hub) sharingOriginConflicts(origin string) bool {
	if h.cfg == nil {
		return false
	}
	c := *h.cfg
	c.Sharing = &SharingConfig{PublicOrigin: origin}
	if h.cfg.Sharing != nil {
		c.Sharing.IngressKey = h.cfg.Sharing.IngressKey
	}
	return c.checkArtifacts() != nil || c.checkPreview() != nil || c.checkSandboxOrigin() != nil
}

// defaultSharingOrigin chooses the hub's own internet-reachable public address (or an online entry hub's public
// address when this hub sits behind a private network) so conversation sharing works with zero extra setup.
func (h *Hub) defaultSharingOrigin() string {
	if h.cfg == nil || h.cfg.Security.PrivateNetworkOnly || h.isMember() {
		return ""
	}
	best := ""
	bestRank := 1 << 30
	consider := func(origin string, local bool) {
		if !publicshare.IsPublicOrigin(origin) || h.sharingOriginConflicts(origin) {
			return
		}
		rank := publicshare.RankOrigin(origin, local)
		if rank < bestRank {
			best, bestRank = origin, rank
		}
	}
	for _, o := range h.localPublicShareOrigins() {
		consider(o, true)
	}
	if v := h.meshView(); v != nil {
		self := h.hubID()
		for _, id := range v.reachableIDs() {
			if id == self {
				continue
			}
			vh := v.hubs[id]
			if vh == nil || !vh.reachable || vh.rec == nil || vh.rec.Center != self {
				continue
			}
			origins := vh.rec.ShareOrigins
			if len(origins) == 0 {
				origins = vh.rec.AppOrigins
			}
			for _, raw := range origins {
				consider(publicshare.PublicURLOrigin(raw), false)
			}
		}
	}
	return best
}

// configuredSharingOrigin is the explicitly set sharing origin: hub.json's, else the one set in the app.
func (h *Hub) configuredSharingOrigin() (raw, source string) {
	if h.cfg != nil && h.cfg.Sharing != nil && strings.TrimSpace(h.cfg.Sharing.PublicOrigin) != "" {
		return h.cfg.Sharing.PublicOrigin, "config"
	}
	if v := h.shareSite.value.Load(); v != nil && v.origin != "" {
		return v.origin, "settings"
	}
	return "", ""
}

// sharingOriginTarget returns the active conversation-sharing origin, where it came from ("config", "settings",
// "default", or ""), and whether it runs as a dedicated share-only host (returning 404 on non-share paths) rather
// than sharing the hub's app origin (serving /share/... alongside the app).
func (h *Hub) sharingOriginTarget() (origin, source string, dedicated bool) {
	if h.cfg == nil || h.cfg.Security.PrivateNetworkOnly || h.isMember() {
		return "", "", false
	}
	if h.cfg.Sharing != nil && strings.TrimSpace(h.cfg.Sharing.PublicOrigin) != "" {
		if o := publicshare.CanonicalOrigin(strings.TrimSpace(h.cfg.Sharing.PublicOrigin)); o != "" {
			return o, "config", !h.isAppOrigin(o, nil)
		}
		return "", "config", false
	}
	if v := h.shareSite.value.Load(); v != nil && v.origin != "" {
		return v.origin, "settings", !v.sameOrigin && !h.isAppOrigin(v.origin, nil)
	}
	if def := h.defaultSharingOrigin(); def != "" {
		return def, "default", false
	}
	return "", "", false
}

// appOrigins are the origins this hub's app (or its online entry hubs) answers at, plus the one this request came
// through. Used to tell whether a configured sharing address is same-origin with the app or a dedicated host.
func (h *Hub) appOrigins(r *http.Request) []string {
	var raws []string
	if h.cfg != nil {
		raws = append(raws, h.cfg.PublicURL)
		raws = append(raws, h.cfg.Public.Advertise...)
		raws = append(raws, h.cfg.Public.LinkAdvertise...)
		if host, port, ok := strings.Cut(strings.TrimSpace(h.cfg.Public.TLSListen), ":"); ok && host != "" && port != "" {
			raws = append(raws, "https://"+h.cfg.Public.TLSListen)
		}
		raws = append(raws, h.localPublicShareOrigins()...)
	}
	if v := h.meshView(); v != nil {
		self := h.hubID()
		for _, id := range v.reachableIDs() {
			if id == self {
				continue
			}
			vh := v.hubs[id]
			if vh == nil || !vh.reachable || vh.rec == nil || vh.rec.Center != self {
				continue
			}
			raws = append(raws, vh.rec.ShareOrigins...)
			raws = append(raws, vh.rec.AppOrigins...)
			raws = append(raws, vh.rec.Endpoints...)
		}
	}
	if r != nil {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if r.Host != "" {
			raws = append(raws, scheme+"://"+r.Host)
			if scheme == "http" {
				// Behind a TLS-terminating reverse proxy r.TLS is nil while browsers reach https://<Host>.
				raws = append(raws, "https://"+r.Host)
			}
		}
		if o := r.Header.Get("Origin"); o != "" {
			raws = append(raws, o)
		}
	}
	var out []string
	for _, raw := range raws {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		if o := publicshare.CanonicalOrigin(u.Scheme + "://" + u.Host); o != "" && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

func (h *Hub) isAppOrigin(origin string, r *http.Request) bool {
	if origin == "" {
		return false
	}
	return slices.Contains(h.appOrigins(r), origin)
}

// checkSharingSite returns the canonical origin, or a code saying why raw can't be the sharing site: not a valid
// origin, private-network-only mode, a private/local address outsiders cannot open, or a conflict with published
// pages, previews, or the sandbox origin.
func (h *Hub) checkSharingSite(raw string, r *http.Request) (string, string) {
	origin := publicshare.CanonicalOrigin(publicshare.NormalizeSiteInput(raw))
	if origin == "" {
		return "", "site_invalid"
	}
	if h.cfg != nil && h.cfg.Security.PrivateNetworkOnly {
		return "", "site_private_network"
	}
	if !publicshare.IsPublicOrigin(origin) {
		return "", "site_private_address"
	}
	if h.cfg == nil {
		return origin, ""
	}
	c := *h.cfg
	c.Sharing = &SharingConfig{PublicOrigin: origin}
	if h.cfg.Sharing != nil {
		c.Sharing.IngressKey = h.cfg.Sharing.IngressKey
	}
	if c.checkPrivateNetworkOnly() != nil {
		return "", "site_private_network"
	}
	if c.checkArtifacts() != nil || c.checkPreview() != nil || c.checkSandboxOrigin() != nil {
		return "", "site_conflict"
	}
	return origin, ""
}

type sharingSiteView struct {
	// Origin is the sharing address in force, canonical; empty when none is available.
	Origin string `json:"origin"`
	// DefaultOrigin is the hub's own public address (or an entry hub's) used when no separate address is set.
	DefaultOrigin string `json:"default_origin,omitempty"`
	// Source: "config" (hub.json, changed there), "settings" (set in the app), "default" (hub's own public address) or "".
	Source string `json:"source"`
	// Ready: links can be created (an origin is in force and the public viewer is installed; without the viewer an
	// origin is set but not ready).
	Ready bool `json:"ready"`
	// HTTP: links travel without encryption; the app shows the warning before creating one.
	HTTP bool `json:"http"`
	// PrivateNetwork is true when the hub is restricted to or only configured with private-network addresses.
	PrivateNetwork bool `json:"private_network,omitempty"`
	// CanEdit: this caller may change it now. Reason says why not when false: "config", "private_network",
	// "member_hub", "needs_admin" or "unavailable".
	CanEdit bool   `json:"can_edit"`
	Reason  string `json:"reason,omitempty"`
}

// sharingSiteEditor reports whether the caller may set the sharing site: on a primary hub with at most one owner,
// an ordinary full credential that is (or, with enroll, becomes) the owner's. Anything else is an administrator's
// job, as before.
func (h *Hub) sharingSiteEditor(ctx context.Context, r *http.Request, enroll bool) (bool, string) {
	if h.isMember() {
		return false, "member_hub"
	}
	if h.cfg != nil && h.cfg.Security.PrivateNetworkOnly {
		return false, "private_network"
	}
	if _, source := h.configuredSharingOrigin(); source == "config" {
		return false, "config"
	}
	p := principalOf(r.Context())
	if p.Role != roleFull {
		return false, "needs_admin"
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false, "needs_admin"
	}
	hash := hashToken(strings.TrimPrefix(auth, "Bearer "))
	owners := h.ownerAuthStore()
	fence := h.singleOwnerClaimStore()
	if owners == nil || fence == nil {
		return false, "unavailable"
	}
	subjects, err := owners.OwnerSubjects(ctx, h.hubID())
	if err != nil {
		return false, "unavailable"
	}
	if len(subjects) > 1 {
		return false, "needs_admin"
	}
	binding, release, err := owners.AdmitOwner(ctx, h.hubID(), hash)
	if err != nil && enroll && h.enrollOnFirstShare(ctx, r, hash) {
		binding, release, err = owners.AdmitOwner(ctx, h.hubID(), hash)
	}
	if err != nil {
		if errors.Is(err, db.ErrOwnerAdmission) && !enroll && publicshare.FirstShareEligible(p.ID, p.Role, p.Kind) {
			// Not the owner's yet, but its first share or this change makes it so (the write decides, under locks).
			return true, ""
		}
		return false, "needs_admin"
	}
	defer release()
	sole, err := fence.IsSoleOwnerSubject(ctx, h.hubID(), *binding.Subject)
	if err != nil || !sole {
		return false, "needs_admin"
	}
	return true, ""
}

func (h *Hub) sharingSiteView(ctx context.Context, r *http.Request) sharingSiteView {
	origin, source, _ := h.sharingOriginTarget()
	def := h.defaultSharingOrigin()
	v := sharingSiteView{
		Origin:        origin,
		DefaultOrigin: def,
		Source:        source,
		Ready:         origin != "" && h.publicShareBuildExists(),
		HTTP:          strings.HasPrefix(origin, "http://"),
		PrivateNetwork: (h.cfg != nil && h.cfg.Security.PrivateNetworkOnly) ||
			(origin == "" && def == "" && !h.isMember()),
	}
	v.CanEdit, v.Reason = h.sharingSiteEditor(ctx, r, false)
	return v
}

func (h *Hub) sharingSiteRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/sharing/site", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		writeJSON(w, h.sharingSiteView(ctx, r))
	})
	api.HandleFunc("PUT /api/v1/sharing/site", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Origin string `json:"origin"`
		}
		if err := decodeJSONBody(w, r, &in, 4<<10); err != nil {
			writeBodyErr(w, err, i18n.Err("http-status.bad_request"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if ok, reason := h.sharingSiteEditor(ctx, r, true); !ok {
			status := http.StatusForbidden
			if reason == "unavailable" {
				status = http.StatusServiceUnavailable
			}
			writeErrCode(w, status, "site_"+reason, i18n.Err("sharing.site_"+reason))
			return
		}
		origin := ""
		sameOrigin := false
		if strings.TrimSpace(in.Origin) != "" {
			var code string
			if origin, code = h.checkSharingSite(in.Origin, r); code != "" {
				writeErrCode(w, http.StatusBadRequest, code, i18n.Err("sharing."+code))
				return
			}
			sameOrigin = h.isAppOrigin(origin, r) || h.defaultSharingOrigin() == ""
		}
		rec := sharingSiteRecord{
			Origin:     origin,
			SameOrigin: sameOrigin,
			SetAt:      time.Now().UTC(),
			SetBy:      principalOf(r.Context()).ID,
		}
		if err := h.store.PutSetting(ctx, sharingSiteSetting, rec); err != nil {
			h.logf("sharing site: save: %v", err)
			writeErr(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		if origin == "" {
			h.shareSite.value.Store(nil)
			h.logf("sharing site cleared in the app")
		} else {
			h.shareSite.value.Store(&sharingSiteValue{origin: origin, sameOrigin: sameOrigin})
			h.logf("sharing site set in the app: %s (same_origin=%v)", origin, sameOrigin)
		}
		// Hand managers the updated origin synchronously and advertise it to entry hubs.
		h.pushDevicesConfigNow()
		h.meshTouch()
		writeJSON(w, h.sharingSiteView(ctx, r))
	})
}
