package extmgr

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
)

// userLocation is the user's time zone, else this machine's: also without a manager (h nil), as in a view built by a
// unit test, where the user's zone is not known either.
func (h *Manager) userLocation() *time.Location {
	if h == nil {
		return time.Local
	}
	if tz := h.userWireTZName(); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.Local
}

// userTZName is the user's zone by name, "" when not known.
func (h *Manager) userTZName() string {
	if h == nil || h.opts.Timezone == nil {
		return ""
	}
	return h.opts.Timezone()
}

// userWireTZName is the validated IANA time zone name published to extensions and node programs (Hub.Timezone):
// "" when unset, invalid, or "Local" (Go's placeholder for a process's own machine clock, not an IANA zone name).
func (h *Manager) userWireTZName() string {
	tz := strings.TrimSpace(h.userTZName())
	if tz == "" || strings.EqualFold(tz, "local") {
		return ""
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == time.Local {
		return ""
	}
	return tz
}

func (h *Manager) runtimeInfo() extension.HubInfo {
	info := extension.HubInfo{Timezone: h.userWireTZName()}
	if h == nil {
		return info
	}
	info.Locale = string(h.userLang())
	if hello := h.hello.Load(); hello != nil {
		if hello.NotifyOccurrences {
			info.Capabilities = []string{"notify_occurrences"}
		} else {
			info.Capabilities = []string{"notify_compat"}
		}
	}
	return info
}
