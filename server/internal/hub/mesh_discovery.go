package hub

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/mdns"
)

// Advertise both discovery names with the same identity. Pairing still requires a code.
const meshService = "_persona-hub._tcp"

func (h *Hub) runDiscovery(ctx context.Context) {
	// The TLS port and pin are known once startPublic ran; a hub without TLS cannot be paired, so it only listens.
	port, fp := h.tlsPin()
	var txt map[string]string
	if port > 0 && fp != "" && !loopbackOnly(h.cfg.Public.TLSListen) {
		txt = map[string]string{"hub_id": h.hubID(), "name": clip(h.hubName(), 60), "tls": strconv.Itoa(port), "fp": fp, "v": clip(h.version, 60)}
	}
	discovery := &compatibleDiscovery{publish: h.discovered}
	browse := func(service, label string) {
		var announcement *mdns.Service
		if txt != nil {
			id := txt["hub_id"]
			announcement = &mdns.Service{Instance: id, Type: service, Host: "persona-" + shortID(id), Port: port, TXT: txt}
		}
		cache := meshBrowseCache{publish: func(e mdns.Entry) {
			discovery.found(service + "/" + strings.ToLower(e.Instance))(e)
		}}
		defer cache.close()
		err := mdns.Run(ctx, mdns.Options{Advertise: announcement, Browse: service, Found: cache.found,
			Logf: func(format string, args ...any) { h.logf("mdns: "+format, args...) }})
		if err != nil && ctx.Err() == nil {
			h.logf("mesh: %s discovery off: %v", label, err)
		}
	}
	go browse(compat.DiscoveryService, "compatibility")
	browse(meshService, "LAN")
}

// The browser owns DNS TTLs. The admin list has a shorter ten-minute lease
// and needs the previous identity when an instance clears or changes its TXT.
type meshBrowseCache struct {
	mu        sync.Mutex
	instances map[string]*meshAdvertisement
	publish   func(mdns.Entry)
}

type meshAdvertisement struct {
	id    string
	timer *time.Timer
}

func (c *meshBrowseCache) found(e mdns.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := strings.ToLower(e.Instance)
	id := e.TXT["hub_id"]
	life := time.Until(e.Seen.Add(10 * time.Minute))
	if old := c.instances[key]; old != nil {
		old.timer.Stop()
		if id != old.id || e.TTL == 0 || life <= 0 {
			c.withdraw(key, old.id)
		}
	}
	if id == "" || e.TTL == 0 || life <= 0 {
		return
	}
	ad := &meshAdvertisement{id: id}
	ad.timer = time.AfterFunc(life, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.instances[key] == ad {
			c.withdraw(key, id)
		}
	})
	meshPut(&c.instances, key, ad)
	c.publish(e)
}

func (c *meshBrowseCache) withdraw(key, id string) {
	delete(c.instances, key)
	c.publish(mdns.Entry{Instance: key, TXT: map[string]string{"hub_id": id}})
}

func (c *meshBrowseCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, ad := range c.instances {
		ad.timer.Stop()
		c.withdraw(key, ad.id)
	}
}

// A loopback-only listener cannot accept the connections its LAN advertisement would invite.
func loopbackOnly(listen string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listen))
	ip, _ := netip.ParseAddr(host)
	return err == nil && (strings.EqualFold(host, "localhost") || ip.Unmap().IsLoopback())
}

// discovered keeps (or, on a goodbye, drops) a hub heard on the LAN.
func (h *Hub) discovered(e mdns.Entry) {
	id := e.TXT["hub_id"]
	if id == "" || id == h.hubID() {
		return
	}
	ms := &h.mesh
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if e.TTL == 0 {
		delete(ms.discovered, id)
		return
	}
	if _, known := ms.discovered[id]; !known && len(ms.discovered) >= 64 {
		return // a LAN full of them: the ones already listed are enough
	}
	port := e.Port
	if p, err := strconv.Atoi(e.TXT["tls"]); err == nil && p > 0 && p <= 65535 {
		port = p
	}
	if port < 1 || port > 65535 {
		delete(ms.discovered, id)
		return
	}
	d := discoveredHub{HubID: id, Name: e.TXT["name"], TLSPort: port, FP: e.TXT["fp"], Version: e.TXT["v"], Seen: e.Seen}
	for _, a := range e.Addrs {
		if a.Is6() && a.Zone() != "" {
			continue // a link-local address only works with its interface: no use to the admin page
		}
		d.Addresses = append(d.Addresses, "https://"+net.JoinHostPort(a.Unmap().String(), strconv.Itoa(port)))
	}
	sort.Slice(d.Addresses, func(i, j int) bool { return endpointKindOf(d.Addresses[i]) < endpointKindOf(d.Addresses[j]) })
	meshPut(&ms.discovered, id, d)
}

// discoveredHubs is what the admin page lists as found on the LAN: not this hub, not the paired ones, heard lately.
func (h *Hub) discoveredHubs() []discoveredHub {
	ms := &h.mesh
	ms.mu.Lock()
	defer ms.mu.Unlock()
	out := []discoveredHub{}
	for id, d := range ms.discovered {
		// The browser refreshes unchanged records silently and emits a goodbye on expiry.
		if _, paired := ms.peers[id]; paired {
			continue
		}
		d.Addresses = nonNilSlice(d.Addresses)
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name || out[i].Name == out[j].Name && out[i].HubID < out[j].HubID
	})
	return out
}
