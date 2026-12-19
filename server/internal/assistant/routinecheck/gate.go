// Package routinecheck holds the scheduled-routine pre-run check (run_if) approval deduplication book and the REST
// write gate that keeps non-device callers from adding or modifying run_if commands without owner confirmation.
//
//persona:layer library
package routinecheck

import (
	"errors"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const roleFull = "full"

// CodeNeedsDevice is the 403 code returned when a non-device caller tries to add or change a task's run_if check
// through the REST API.
const CodeNeedsDevice = "routine_check_needs_device"

// ErrNeedsDevice is the 403 message returned for a refused REST run_if write.
var ErrNeedsDevice = errors.New("adding or changing a scheduled task's run_if check over REST requires one of your own signed-in devices; agents configure run_if through schedule_routine, which you confirm on the phone")

// OwnDeviceRequest reports whether r was relayed by the hub for one of the user's own signed-in full devices
// (matching the hub's PersonHeader contract: never the hub master token, a pairing code, an extension, or a
// restricted device, and fail-closed when the hub's headers are absent).
func OwnDeviceRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	return r.Header.Get(assistantwire.RoleHeader) == roleFull &&
		strings.TrimSpace(r.Header.Get(assistantwire.ExtensionHeader)) == "" &&
		r.Header.Get(assistantwire.PersonHeader) == "1"
}

// RequiresDevice reports whether a REST task write is adding a new run_if check or substantively changing an existing
// one. Leaving run_if unchanged, omitting it, or clearing it (nextPresent == false) never requires an owner device.
func RequiresDevice(nextPresent, sameAsPrev bool) bool {
	return nextPresent && !sameAsPrev
}

// RefuseWrite answers 403 with CodeNeedsDevice when r adds or substantively changes run_if without coming from one of
// the user's own signed-in full devices, and reports whether it refused the request.
func RefuseWrite(w http.ResponseWriter, r *http.Request, nextPresent, sameAsPrev bool) bool {
	if !RequiresDevice(nextPresent, sameAsPrev) || OwnDeviceRequest(r) {
		return false
	}
	apierr.WriteCode(w, http.StatusForbidden, CodeNeedsDevice, ErrNeedsDevice)
	return true
}
