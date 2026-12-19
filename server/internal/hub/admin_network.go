package hub

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// These fields are JSON arrays even when the configuration omits them.
func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func cidrStrings(cidrs []netip.Prefix) []string {
	out := make([]string, len(cidrs))
	for i, p := range cidrs {
		out[i] = p.String()
	}
	return out
}

func (h *Hub) adminNetworkView(r *http.Request) map[string]any {
	scope := h.adminScope()
	h.admin.mu.Lock()
	file := h.admin.file
	h.admin.mu.Unlock()
	disk, _ := h.diskConfig()
	public := h.cfg.Public
	publicURL := h.cfg.PublicURL
	if disk != nil { // what the page edits: the file, which may be ahead of the running hub
		public, publicURL = disk.Public, disk.PublicURL
	}
	port, fp := h.tlsPin()
	if port <= 0 {
		port, fp = 0, ""
	}
	allowed := map[string]bool{}
	for _, access := range []string{accessLoopback, accessLAN, accessCIDRs, accessAny} {
		s := adminScope{access: access, cidrs: scope.cidrs, trusted: scope.trusted}
		allowed[access] = h.adminWouldAllow(r, s)
	}
	return map[string]any{
		"listen": h.cfg.Listen, "public_url": publicURL, "public_url_from_env": identity.Getenv("PERSONA_PUBLIC_URL") != "",
		"tls": map[string]any{"listen": public.TLSListen, "port": port, "fp": fp}, "advertise": nonNilSlice(public.Advertise),
		"advertise_ipv6": (public.AdvertiseIPv6 == nil && !h.cfg.Security.PrivateNetworkOnly) || (public.AdvertiseIPv6 != nil && *public.AdvertiseIPv6),
		"advertise_lan":  public.AdvertiseLAN == nil || *public.AdvertiseLAN,
		"endpoints":      h.endpointList(),
		"security": map[string]any{
			"trusted_cidrs": nonNilSlice(h.cfg.Security.TrustedCIDRs), "allow_public_plaintext": h.cfg.Security.AllowPublicPlaintext,
			"plaintext_loopback_only": h.cfg.Security.PlaintextLoopbackOnly,
			"private_network_only":    h.cfg.Security.PrivateNetworkOnly,
		},
		"admin": map[string]any{
			"access": scope.access, "cidrs": cidrStrings(scope.cidrs), "session_hours": file.sessionLifetime(), "from_env": scope.fromEnv,
			"container": h.adminContainer(),
		},
		"you":     map[string]any{"address": remoteIP(r).String(), "tls": r.TLS != nil, "allowed": allowed},
		"restart": h.pendingRestart(h.requestLang(r)),
	}
}

// Applying edits in order preserves the configuration's field order and leaves omitted fields alone.
type networkField struct {
	key   string
	value any // nil deletes the field
}

func editNetworkSection(o *jsonObject, section string, fields []networkField) error {
	if len(fields) == 0 {
		return nil
	}
	child, err := o.Object(section)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if f.value == nil {
			child.Del(f.key)
		} else if err := child.Set(f.key, f.value); err != nil {
			return err
		}
	}
	o.SetObject(section, child)
	return nil
}

func (h *Hub) adminNetworkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/network", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, h.adminNetworkView(r))
	})
	mux.HandleFunc("PUT /api/v1/admin/network/access", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Access string   `json:"access"`
			CIDRs  []string `json:"cidrs"`
			Force  bool     `json:"force"`
		}
		if !readAdminJSON(w, r, &in) {
			return
		}
		current := h.adminScope()
		if current.fromEnv {
			writeErrCode(w, http.StatusConflict, "from_env",
				errors.New("the scope comes from PERSONA_ADMIN_ACCESS: change it where the hub is deployed"))
			return
		}
		cfg := AdminConfig{Access: strings.TrimSpace(in.Access)}
		if cfg.Access == accessCIDRs {
			cfg.CIDRs = in.CIDRs
		}
		next, err := scopeFrom(cfg)
		if err != nil || cfg.Access == "" {
			writeErrCode(w, http.StatusBadRequest, "invalid_access", errors.New("access: loopback, lan, cidrs or any"))
			return
		}
		if cfg.Access == accessCIDRs {
			if len(next.cidrs) == 0 {
				writeErrCode(w, http.StatusBadRequest, "invalid_cidr", errors.New("cidrs needs at least one network"))
				return
			}
			cfg.CIDRs = cidrStrings(next.cidrs)
		}
		next.trusted = current.trusted
		if !narrowerAccess(current, next) {
			writeErrCode(w, http.StatusForbidden, "widen_cli_only",
				errors.New("the admin UI only narrows its scope: widen it on the hub's machine (personad hub admin access)"))
			return
		}
		if !in.Force && !h.adminWouldAllow(r, next) {
			writeErrCode(w, http.StatusConflict, "would_lock_you_out", errors.New("this browser would be outside the new scope"))
			return
		}
		fields := []networkField{{"access", cfg.Access}}
		if cfg.Access == accessCIDRs {
			fields = append(fields, networkField{"cidrs", cfg.CIDRs})
		}
		err = editHubJSON(h.cfg.dir, func(o *jsonObject) error { return editNetworkSection(o, "admin", fields) })
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		h.admin.mu.Lock()
		h.admin.file.Access = cfg.Access
		if cfg.Access == accessCIDRs {
			h.admin.file.CIDRs = cfg.CIDRs
		}
		h.admin.mu.Unlock()
		h.logf("admin: access narrowed to %s from the admin UI", cfg.Access)
		writeJSON(w, h.adminNetworkView(r))
	})
	mux.HandleFunc("PUT /api/v1/admin/network/public", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			PublicURL *string   `json:"public_url"`
			TLSListen *string   `json:"tls_listen"`
			Advertise *[]string `json:"advertise"`
		}
		if !readAdminJSON(w, r, &in) {
			return
		}
		// The deployment owns PERSONA_PUBLIC_URL. Allow an unchanged value alongside other edits.
		if env := identity.Getenv("PERSONA_PUBLIC_URL"); env != "" && in.PublicURL != nil {
			if strings.TrimSpace(*in.PublicURL) != env {
				writeErrCode(w, http.StatusConflict, "from_env", errors.New("public_url comes from PERSONA_PUBLIC_URL: change it where the hub is deployed"))
				return
			}
			in.PublicURL = nil
		}
		if in.PublicURL != nil {
			v := strings.TrimSpace(*in.PublicURL)
			if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				writeErrCode(w, http.StatusBadRequest, "invalid_public_url", i18n.Err("hub-admin_network.invalid_public_url"))
				return
			}
			*in.PublicURL = v
		}
		var fields []networkField
		if in.TLSListen != nil {
			v := strings.TrimSpace(*in.TLSListen)
			if v != "" {
				host, port, err := net.SplitHostPort(v)
				n, portErr := strconv.Atoi(port)
				_, hostErr := netip.ParseAddr(host)
				if err != nil || portErr != nil || n < 1 || n > 65535 || host != "" && hostErr != nil {
					writeErrCode(w, http.StatusBadRequest, "invalid_tls_listen", i18n.Err("hub-admin_network.invalid_tls_listen"))
					return
				}
				if _, current, err := net.SplitHostPort(h.cfg.Listen); err == nil && port == current {
					writeErrCode(w, http.StatusBadRequest, "invalid_tls_listen", i18n.Err("hub-admin_network.tls_listen_same_port"))
					return
				}
			}
			field := networkField{key: "tls_listen"}
			if v != "" {
				field.value = v
			}
			fields = append(fields, field)
		}
		if in.Advertise != nil {
			var advertise []string
			for _, a := range *in.Advertise {
				if a = strings.TrimSpace(a); a == "" {
					continue
				}
				if strings.ContainsAny(a, " \t\n") || len(a) > 300 {
					writeErrCode(w, http.StatusBadRequest, "invalid_advertise", i18n.Err("hub-admin_network.invalid_advertise"))
					return
				}
				advertise = append(advertise, a)
			}
			field := networkField{key: "advertise"}
			if len(advertise) != 0 {
				field.value = advertise
			}
			fields = append(fields, field)
		}
		err := editHubJSON(h.cfg.dir, func(o *jsonObject) error {
			if in.PublicURL != nil {
				if err := o.Set("public_url", *in.PublicURL); err != nil {
					return err
				}
			}
			return editNetworkSection(o, "public", fields)
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		h.logf("admin: network settings written to hub.json (used after a restart)")
		writeJSON(w, h.adminNetworkView(r))
	})
}

const machineNetworkTimeout = 15 * time.Second

// Full devices may request diagnostics. The node always receives empty probe parameters.
func (h *Hub) machineNetwork() http.HandlerFunc {
	return h.withMachine(func(w http.ResponseWriter, r *http.Request, m *Machine) {
		if principalOf(r.Context()).Role != roleFull {
			writeErr(w, http.StatusForbidden, errors.New("machine network diagnostics require a full device"))
			return
		}
		if out, ok := h.callNode(w, r, m, proto.MethodMachineNetwork, proto.MachineNetworkParams{}, machineNetworkTimeout, "", nil); ok {
			writeRawJSON(w, out)
		}
	})
}

func (h *Hub) machineNetworkRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/machines/{mid}/network", h.machineNetwork())
}
