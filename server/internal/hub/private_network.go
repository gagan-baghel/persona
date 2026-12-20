package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/hub/publicshare"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Check every route, including requests whose original source was classified by a mesh member.
func (h *Hub) privateNetworkOnly(next http.Handler) http.Handler {
	if !h.cfg.Security.PrivateNetworkOnly {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.sourceOf(r) == sourcePublic {
			h.securityError(w, r, http.StatusForbidden, codePrivateNetworkOnly, 0)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const codePrivateNetworkOnly = "private_network_only"

var errPrivateNetworkConflicts = errors.New("security.private_network_only is on, and hub.json reaches past the private network")

// Report all configuration settings that reach outside the private network.
func (c *Config) checkPrivateNetworkOnly() error {
	if !c.Security.PrivateNetworkOnly {
		return nil
	}
	var conflicts []string
	if c.Security.AllowPublicPlaintext {
		conflicts = append(conflicts, "security.allow_public_plaintext: remove it")
	}
	if c.Public.DDNS != nil {
		conflicts = append(conflicts, "public.ddns publishes the hub's address in public DNS: remove it")
	}
	if c.Public.AdvertiseIPv6 != nil && *c.Public.AdvertiseIPv6 {
		conflicts = append(conflicts, "public.advertise_ipv6 hands out global IPv6 addresses: remove it or set it to false")
	}
	for _, raw := range slices.Concat([]string{c.PublicURL}, c.Public.Advertise, c.Public.LinkAdvertise) {
		if ip, ok := publicAddressIn(raw); ok {
			conflicts = append(conflicts, fmt.Sprintf("%q names the public address %s: use a private address or an internal name", raw, ip))
		}
	}
	if c.Sharing != nil && strings.TrimSpace(c.Sharing.PublicOrigin) != "" {
		conflicts = append(conflicts, "sharing.public_origin publishes shared sessions to viewers without credentials: remove it")
	}
	if c.Artifacts != nil && (strings.TrimSpace(c.Artifacts.PublicOrigin) != "" || len(c.Artifacts.AliasOrigins) > 0) {
		conflicts = append(conflicts, "artifacts.public_origin publishes static web pages to viewers without credentials: remove it")
	}
	if c.Update.Development != nil {
		conflicts = append(conflicts, "update.development fetches from github.com: remove it")
	}
	for _, m := range c.Machines {
		switch {
		case m.Kind == "tailcat":
			conflicts = append(conflicts, fmt.Sprintf("machines %q is kind tailcat, which relays over the internet: use kind service or link", m.ID))
		case strings.TrimSpace(m.TailcatAddr) != "":
			conflicts = append(conflicts, fmt.Sprintf("machines %q has tailcat_addr, which relays over the internet: remove it", m.ID))
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	return fmt.Errorf("%w:\n- %s", errPrivateNetworkConflicts, strings.Join(conflicts, "\n- "))
}

// Classify literal addresses only. Internal DNS owns hostnames.
func publicAddressIn(raw string) (netip.Addr, bool) {
	host := strings.TrimSpace(raw)
	if scheme, authority, absolute := strings.Cut(host, "://"); absolute {
		if scheme == "http" || scheme == "https" {
			if ap, err := netip.ParseAddrPort(authority); err == nil && ap.Addr().Zone() == "" {
				return publicshare.PublicIP(ap.Addr())
			}
		}
		u, err := url.Parse(host)
		if err != nil {
			return netip.Addr{}, false
		}
		host = u.Hostname()
	} else {
		if strings.HasPrefix(host, "[") || strings.Count(host, ":") == 1 {
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
		}
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	ip, _ := netip.ParseAddr(host)
	return publicshare.PublicIP(ip)
}

// Background pushes require a device key. Alerts without a key carry only the fallback.
var errNoPushKey = errors.New("office network mode: the phone registered no push key, so a background push is not sent")

// APNs sees the localized fallback; the device decrypts the sealed payload.
func (p *Pusher) sealedDirect(d Device, pushType string, payload map[string]any) ([]byte, error) {
	var sealed string
	if d.PushKey != "" {
		var err error
		sealed, err = p.sealFor(d, payload)
		if err != nil {
			return nil, fmt.Errorf("seal: %w", err)
		}
	}
	var out map[string]any
	switch pushType {
	case "background":
		if sealed == "" {
			return nil, errNoPushKey
		}
		out = map[string]any{"aps": map[string]any{"content-available": 1}}
	default:
		l := p.langOf(d)
		out = map[string]any{"aps": map[string]any{
			"alert":           map[string]any{"title": "Persona", "body": i18n.T(l, "push.sealed_fallback")},
			"mutable-content": 1, "sound": "default",
		}}
	}
	if sealed != "" {
		out["e"] = sealed
	}
	return json.Marshal(out)
}
