package assistantrecovery

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Switched reports whether marker is an active move to another model, not an exhausted or no-switch record. From may
// legitimately be empty when the conversation follows the launcher default.
func Switched(r *proto.ModelRecovery) bool {
	return r != nil && !r.ChainExhausted && r.To != "" && r.From != r.To
}

// ProbeFrom is the concrete model to probe. Explicit and older persisted records use From; a launcher default keeps
// its requested From and carries its resolved identity separately.
func ProbeFrom(r *proto.ModelRecovery) string {
	if r == nil {
		return ""
	}
	if r.ProbeFrom != "" {
		return r.ProbeFrom
	}
	return r.From
}

// IsOriginal reports whether model is the conversation's original configured model recorded in marker r, rather than
// a fallback target chosen by automatic recovery (#15622).
func IsOriginal(r *proto.ModelRecovery, model string) bool {
	if r == nil || model == "" {
		return false
	}
	return model == r.From || ((r.From == "" || r.From == "default") && r.ProbeFrom != "" && model == r.ProbeFrom)
}

// TargetsModel reports whether marker r identifies model as a fallback target chosen by automatic recovery rather
// than the conversation's original configured model (#15622).
func TargetsModel(r *proto.ModelRecovery, model string) bool {
	if r == nil || model == "" || IsOriginal(r, model) {
		return false
	}
	if r.To == model {
		return true
	}
	// A chain that never switched leaves From and To empty while still recording the original model in Tried.
	if !r.ChainExhausted || (r.From == "" && r.To == "") {
		return false
	}
	return contains(r.Tried, model)
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// UnavailableKey is the map key for a launcher/model pair in the node's unavailable set.
func UnavailableKey(launcher, model string) string { return launcher + "\x00" + model }

// StatusOK is the probe's rule: only a 2xx proves the configured model is served and has quota right now.
func StatusOK(status int) bool { return status >= 200 && status < 300 }

// RootURL validates and trims a gateway base URL.
func RootURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("bad gateway url %q", base)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// DropUnavailableKeys returns the unavailable-map keys that a release of configured drops for launcher: the
// configured model itself and any marker From/ProbeFrom identity. Keys from another launcher are kept. The map is
// not mutated; the caller applies the returned deletions under its lock.
func DropUnavailableKeys(unavailable map[string]time.Time, launcher, configured string, marker *proto.ModelRecovery) []string {
	probeFrom := ProbeFrom(marker)
	var drop []string
	for k := range unavailable {
		l, model, ok := strings.Cut(k, "\x00")
		// Only this conversation's original launcher supplied the availability evidence. A same-named model on another
		// launcher, or on an unidentified one, keeps its own unavailable record.
		if !ok || l != launcher {
			continue
		}
		if model == configured || marker != nil && (model == marker.From || model == probeFrom) {
			drop = append(drop, k)
		}
	}
	return drop
}
