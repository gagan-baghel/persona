package hub

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

// Live voice call origin attribution (#32282):
//
// When a paired user device holds an active WebSocket to a voice extension (/api/v1/extensions/{id}/ws),
// the voice extension relays the user's spoken delegations to the main conversation using its own hub
// credential (the hub's master token for the built-in voice extension, or an extension token for a
// marketplace/relayed voice package). Without attribution, originDeviceID(ctx) is empty and downstream
// connectors such as Ensemble reject personal-agent writes as unattended background tasks.
//
// Security boundary:
//   - Only active WebSocket connections from verified, non-revoked, registered full paired user devices
//     to genuine kind=="voice" extensions are tracked; closing the socket or revoking the device removes
//     the entry immediately.
//   - Only voice delegation sends carrying X-Persona-Voice-Origin-Device from either the exact voice
//     extension holding that live socket (roleExtension) or the hub's master token while the default
//     manager's voice extension holds that live socket (built-in voice) receive the paired origin_device_id.
//   - Scheduled tasks, supervision turns, non-voice extensions, pairing codes, revoked devices, ended
//     calls, continuous meeting calls, and forwarded member-local master calls never receive it.
//   - personSent(ctx) / Human is intentionally NOT elevated, so voice never bypasses Human-only gates
//     (secret handoff, Always rules, outbound screen approval).

type voiceOriginDeviceKey struct{}

type voiceCallKey struct {
	manager  string
	extID    string
	deviceID string
}

type liveVoiceCalls struct {
	mu     sync.Mutex
	counts map[voiceCallKey]int
}

func (c *liveVoiceCalls) add(manager, extID, deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[voiceCallKey]int{}
	}
	c.counts[voiceCallKey{manager: manager, extID: extID, deviceID: deviceID}]++
}

func (c *liveVoiceCalls) remove(manager, extID, deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := voiceCallKey{manager: manager, extID: extID, deviceID: deviceID}
	if n := c.counts[k]; n <= 1 {
		delete(c.counts, k)
	} else {
		c.counts[k] = n - 1
	}
}

func (c *liveVoiceCalls) has(manager, extID, deviceID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[voiceCallKey{manager: manager, extID: extID, deviceID: deviceID}] > 0
}

func (c *liveVoiceCalls) hasForManager(manager, deviceID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, n := range c.counts {
		if n > 0 && k.manager == manager && k.deviceID == deviceID {
			return true
		}
	}
	return false
}

// isVoiceExtension reports whether extID on managerID is a genuine kind=="voice" extension.
// Older managers that do not declare VoiceExtensions fall back to matching only "voice".
func (h *Hub) isVoiceExtension(managerID, extID string) bool {
	if extID == "" {
		return false
	}
	if r := h.extReportOf(managerID); r != nil && r.VoiceExtensionsDeclared {
		return slices.Contains(r.VoiceExtensions, extID)
	}
	return extID == "voice"
}

// trackLiveVoiceCall records an active voice WebSocket call for a verified, non-revoked registered
// full paired user device and returns a cleanup function called when the proxied socket ends.
func (h *Hub) trackLiveVoiceCall(origCtx context.Context, r *http.Request, managerID string) func() {
	if r == nil || r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return func() {}
	}
	extID, leaf, ok := isVoiceExtensionPath(r.URL.Path)
	if !ok || leaf != "ws" || !h.isVoiceExtension(managerID, extID) {
		return func() {}
	}
	p := principalOf(origCtx)
	if !p.registeredDevice || p.Role != roleFull || p.ID == "" || p.PairHash != "" || p.Extension != "" || h.isDeviceRevoked(p.ID) {
		return func() {}
	}
	devID := sanitizeVoiceOriginDevice(p.ID)
	if devID == "" {
		return func() {}
	}
	h.ext.voiceCalls.add(managerID, extID, devID)
	var once sync.Once
	return func() {
		once.Do(func() {
			h.ext.voiceCalls.remove(managerID, extID, devID)
		})
	}
}

func sanitizeVoiceOriginDevice(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 || strings.Contains(s, ",") {
		return ""
	}
	if strings.HasPrefix(s, "pair_") || strings.HasPrefix(s, "extension:") {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return ""
		}
	}
	return s
}

func voiceOriginHeaderValues(h http.Header) []string {
	var vals []string
	for k, v := range h {
		if strings.EqualFold(k, extwire.HeaderVoiceOriginDevice) {
			vals = append(vals, v...)
		}
	}
	return vals
}

// verifyVoiceOriginDevice validates X-Persona-Voice-Origin-Device against the hub's active live voice
// WebSockets and caller principal. Returns "" whenever the claim is absent, malformed, revoked, or
// not backed by a live voice call belonging to the caller.
func (h *Hub) verifyVoiceOriginDevice(r *http.Request) string {
	if r == nil || forwardedLocal(r) {
		return ""
	}
	if originDeviceID(r.Context()) != "" {
		return "" // a paired device always keeps its own authenticated identity
	}
	vals := voiceOriginHeaderValues(r.Header)
	if len(vals) != 1 {
		return ""
	}
	dev := sanitizeVoiceOriginDevice(vals[0])
	if dev == "" || h.isDeviceRevoked(dev) {
		return ""
	}
	p := principalOf(r.Context())
	switch {
	case p.Role == roleExtension:
		if p.Extension == "" || p.Manager == "" {
			return ""
		}
		if h.ext.voiceCalls.has(p.Manager, p.Extension, dev) {
			return dev
		}
	case p.Role == roleFull && p.ID == "" && p.PairHash == "" && p.Extension == "":
		if h.ext.voiceCalls.hasForManager(assistantwire.AssistantID, dev) {
			return dev
		}
	}
	return ""
}

// withVerifiedVoiceOrigin attaches the hub-verified paired device ID of an active voice call to r's
// context so downstream SendParams / keepUndelivered / relayHTTP preserve origin_device_id.
func (h *Hub) withVerifiedVoiceOrigin(r *http.Request) *http.Request {
	dev := h.verifyVoiceOriginDevice(r)
	if dev == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), voiceOriginDeviceKey{}, dev))
}
