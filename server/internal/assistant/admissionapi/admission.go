// Package admissionapi serves the admission settings API the Settings UI consumes:
// GET /api/v1/assistant/admission reads the setting with each computer's effective lines and the window in force now;
// PUT replaces it with optimistic concurrency. It owns no policy: validation, window matching and limit resolution are
// admissionline's, and the store, devices and clock are the assistant's, behind Host.
//
//persona:layer application
package admissionapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Routes are the two patterns this package registers; the manager relays them and the hub scopes them.
var Routes = []string{
	assistantwire.RouteAdmissionSettings,
	assistantwire.RouteAdmissionSettingsWrite,
}

// ErrValidation marks a write the setting's rules refuse (400). ErrConflict marks a stale expected_revision (409).
var (
	ErrValidation = errors.New("invalid admission settings")
	ErrConflict   = errors.New("admission setting revision conflict")
)

// Host is what the API needs from the assistant: the setting with each computer's effective lines, and the
// compare-and-set write (which validates, stores, refreshes the cache and wakes queued starts).
type Host interface {
	AdmissionView(ctx context.Context) (assistantwire.AdmissionView, error)
	// SaveAdmission writes the raw settings document when the stored revision equals expected, returning the new view.
	// It wraps a refused document with ErrValidation and a stale revision with ErrConflict.
	SaveAdmission(ctx context.Context, expected int64, settings json.RawMessage) (assistantwire.AdmissionView, error)
}

// RegisterRoutes mounts the read and the write on the manager's mux.
func RegisterRoutes(handle func(string, http.HandlerFunc), host Host) {
	handle(assistantwire.RouteAdmissionSettings, read(host))
	handle(assistantwire.RouteAdmissionSettingsWrite, write(host))
}

func read(host Host) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := host.AdmissionView(r.Context())
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		apierr.WriteJSON(w, out)
	}
}

func write(host Host) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change admission settings"))
			return
		}
		var in struct {
			ExpectedRevision *int64          `json:"expected_revision"`
			Settings         json.RawMessage `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if in.ExpectedRevision == nil || *in.ExpectedRevision < 0 {
			apierr.Write(w, http.StatusBadRequest, errors.New("expected_revision is required and must not be negative"))
			return
		}
		if len(in.Settings) == 0 || string(in.Settings) == "null" {
			apierr.Write(w, http.StatusBadRequest, errors.New("settings is required"))
			return
		}
		out, err := host.SaveAdmission(r.Context(), *in.ExpectedRevision, in.Settings)
		switch {
		case errors.Is(err, ErrValidation):
			apierr.Write(w, http.StatusBadRequest, err)
		case errors.Is(err, ErrConflict):
			apierr.Write(w, http.StatusConflict, errors.New("the admission setting changed since expected_revision; read it again"))
		case err != nil:
			apierr.Write(w, http.StatusServiceUnavailable, err)
		default:
			apierr.WriteJSON(w, out)
		}
	}
}
