package hub

import (
	"net/netip"

	"github.com/nwverse/persona/server/internal/hub/httpauth"
)

// Container-gateway parsing now lives in hub/httpauth/admin_gateway.go. The root keeps the lowercase wrappers the
// ingress/gate call sites and white-box tests use, plus the h.admin.gateways seam binding.

func containerGateway(ip netip.Addr) bool { return httpauth.ContainerGateway(ip, nil) }

func cachedContainerGateways() []netip.Addr { return httpauth.CachedContainerGateways() }

func containerGateways(route, route6 string, prefixes []netip.Prefix) []netip.Addr {
	return httpauth.ContainerGateways(route, route6, prefixes)
}

func (h *Hub) adminGateway(ip netip.Addr) bool {
	if h.admin.gateways != nil {
		return slicesContainsAddr(h.admin.gateways(), ip.Unmap().WithZone(""))
	}
	return httpauth.ContainerGateway(ip, nil)
}

func slicesContainsAddr(list []netip.Addr, ip netip.Addr) bool {
	for _, a := range list {
		if a == ip {
			return true
		}
	}
	return false
}
