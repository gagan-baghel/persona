package hub

import (
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// How this hub's pushes reach a device, and why one does not go (docs/operations/push-relay.md, #5998).
const (
	pushDirect      = "direct" // the hub's own APNs key (apns.json)
	pushRelay       = "relay"  // the relay the phone registered with
	pushNone        = "none"
	pushNoToken     = "no_token"     // the device has no APNs token: notifications not allowed, or APNs refused it
	pushRelayFailed = "relay_failed" // the phone's relay registration failed (Detail: its words)
	pushNoRelay     = "no_relay"     // no apns.json, and the phone names no relay (a build without one, or an older app)
	pushFailed      = "push_failed"  // the way is there, but the last push did not go (Detail: APNs' or the relay's words)
	pushNoKey       = "no_push_key"  // office network mode: the phone registered no push key, so nothing it can open is sent
	relayErrorMax   = 300            // bounds what a phone may say about its relay registration
)

// pushRoute is a device's way, as the devices API, Settings › Devices and `hub doctor` show it.
type pushRoute struct {
	Route    string     `json:"route"`
	Reason   string     `json:"reason,omitempty"`
	Detail   string     `json:"detail,omitempty"`
	FailedAt *time.Time `json:"failed_at,omitempty"`
}

// pushFailure is the last push to a device that did not go. Kept in memory: the next push says again.
type pushFailure struct {
	text string
	at   time.Time
}

// routeOf is d's way now.
func (p *Pusher) routeOf(d Device) pushRoute {
	var r pushRoute
	switch {
	case d.APNSToken == "":
		return pushRoute{Route: pushNone, Reason: pushNoToken}
	case p.directFor(d):
		r.Route = pushDirect
	case p.relayed(d):
		r.Route = pushRelay
	case d.RelayError != "":
		detail := d.RelayError
		if d.RelayURL != "" {
			detail += " (relay " + d.RelayURL + ")"
		}
		return pushRoute{Route: pushNone, Reason: pushRelayFailed, Detail: detail}
	case d.RelayURL != "" && d.RelayGrant != "":
		return pushRoute{Route: pushNone, Reason: pushRelayFailed, Detail: "no push key"}
	default:
		return pushRoute{Route: pushNone, Reason: pushNoRelay}
	}
	p.mu.Lock()
	f, failed := p.failed[d.DeviceID]
	p.mu.Unlock()
	if failed {
		at := f.at
		r.Reason, r.Detail, r.FailedAt = pushFailed, f.text, &at
	}
	return r
}

// routeOfID is the way of the device with this id; ok false when the hub has no such device.
func (p *Pusher) routeOfID(id string) (pushRoute, bool) {
	d, ok := p.device(id)
	if !ok {
		return pushRoute{}, false
	}
	return p.routeOf(d), true
}

// pushed notes how a push to d's own token went, ignoring stale outcomes after target change or removal.
func (p *Pusher) pushed(d Device, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		cur, ok := p.devices[d.DeviceID]
		if !ok || !samePushTarget(cur, d) {
			return
		}
		p.failed[d.DeviceID] = pushFailure{text: clipRelayError(err.Error()), at: p.now().UTC()}
		return
	}
	if p.acceptedLocked(d) {
		delete(p.failed, d.DeviceID)
	}
}

// pushedAs is pushed for pushType; Live Activity pushes use their own token and neither set nor clear push_failed.
func (p *Pusher) pushedAs(d Device, pushType string, err error) {
	if pushType != "liveactivity" {
		p.pushed(d, err)
		return
	}
	if err == nil {
		p.mu.Lock()
		p.acceptedLocked(d)
		p.mu.Unlock()
	}
}

// acceptedLocked records LastPushAt when APNs or the relay accepted a push for d's current target. p.mu is held.
func (p *Pusher) acceptedLocked(d Device) bool {
	cur, ok := p.devices[d.DeviceID]
	if !ok || !samePushTarget(cur, d) {
		return false
	}
	cur.LastPushAt = p.now().UTC()
	p.devices[d.DeviceID] = cur
	if p.acceptedDirty == nil {
		p.acceptedDirty = map[string]bool{}
	}
	p.acceptedDirty[d.DeviceID] = true
	return true
}

// settingsOnly marks a preferences-only row that never registered for APNs (#1911).
func settingsOnly(d Device) bool { return d.APNSToken == "" && d.Kind == "" }

// routesByCredential returns the latest registered device route per credential, skipping settings-only rows.
func (p *Pusher) routesByCredential() map[string]pushRoute {
	out := map[string]pushRoute{}
	if p == nil {
		return out
	}
	for _, d := range p.list() {
		if d.Credential != "" && !settingsOnly(d) {
			if _, seen := out[d.Credential]; !seen {
				out[d.Credential] = p.routeOf(d)
			}
		}
	}
	return out
}

// list is every device, newest registration first.
func (p *Pusher) list() []Device {
	p.mu.Lock()
	out := make([]Device, 0, len(p.devices))
	for _, d := range p.devices {
		out = append(out, d)
	}
	p.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// pushDevice is one device in GET /api/v1/devices/push.
type pushDevice struct {
	DeviceID  string    `json:"device_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	UpdatedAt time.Time `json:"updated_at"`
	Push      pushRoute `json:"push"`
}

// pushRoutes serves GET /api/v1/devices/push for device and Web Push routes.
func (h *Hub) pushRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/devices/push", func(w http.ResponseWriter, r *http.Request) {
		devices := []pushDevice{}
		direct := false
		if h.push != nil {
			direct = h.push.direct != nil
			for _, d := range h.push.list() {
				if !settingsOnly(d) {
					devices = append(devices, pushDevice{DeviceID: d.DeviceID, Name: d.Name, Kind: d.Kind, UpdatedAt: d.UpdatedAt, Push: h.push.routeOf(d)})
				}
			}
		}
		writeJSON(w, map[string]any{"direct": direct, "devices": devices, "web": h.webPushList()})
	})
}

// pushReady reports whether any registered device or current Web Push browser has a usable push route.
func (h *Hub) pushReady() bool {
	if h.push == nil {
		return false
	}
	for _, d := range h.push.list() {
		if r := h.push.routeOf(d).Route; (r == pushRelay || r == pushDirect && (!h.push.privateOnly || d.PushKey != "")) &&
			!h.push.isRevoked(d.Credential) && !h.push.isRevoked(d.CredentialID) {
			return true
		}
	}
	w := h.push.webPusher()
	if key := w.currentKey(); key != "" {
		for _, s := range w.list() {
			if s.Key == key && !w.isRevoked(s.Credential) {
				return true
			}
		}
	}
	return false
}

// clipRelayError keeps what a phone or a failed push says to one line of relayErrorMax bytes.
func clipRelayError(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= relayErrorMax {
		return s
	}
	cut := relayErrorMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
