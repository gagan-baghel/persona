// Refusal is a stateless, user-facing rejection of an upload or patch request: the HTTP status, the stable machine
// code and the localized message. Its fields stay unexported so the library introduces no exported-field record;
// NewRefusal builds it and the root HTTP layer reads it through accessors.
package lookupload

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lookmedia"
)

// UploadRefusal is the typed refusal the hub root maps to an error response. It carries the same status, code and
// i18n arguments the root's former lookUploadError did, so every HTTP response and localized message is unchanged.
type UploadRefusal struct {
	status int
	code   string
	err    error
}

// NewRefusal builds a refusal for code under the hub-look_uploads i18n namespace.
func NewRefusal(status int, code string, args ...i18n.Args) *UploadRefusal {
	return &UploadRefusal{status: status, code: code, err: i18n.Err("hub-look_uploads."+code, args...)}
}

// Status is the HTTP status to answer with.
func (r *UploadRefusal) Status() int { return r.status }

// Code is the stable machine-readable error code.
func (r *UploadRefusal) Code() string { return r.code }

// Err is the localized message error.
func (r *UploadRefusal) Err() error { return r.err }

// Error implements error with the default-language message, as the root's former refusal did.
func (r *UploadRefusal) Error() string { return r.err.Error() }

// AsRefusal returns the UploadRefusal wrapped in err, or nil.
func AsRefusal(err error) *UploadRefusal {
	var r *UploadRefusal
	if errors.As(err, &r) {
		return r
	}
	return nil
}

// MaxImageMB is the per-picture limit in whole MiB used by the too_large message.
const MaxImageMB = lookmedia.MaxImageBytes >> 20

// MaxTotalImageMB is the across-request limit in whole MiB used by the too_large message.
const MaxTotalImageMB = lookmedia.MaxRequestImages >> 20

// MediaErr maps a lookmedia decode/normalize failure to the same localized refusal the root mapped before the move.
func MediaErr(err error) error {
	switch {
	case errors.Is(err, lookmedia.ErrTooSmall):
		return NewRefusal(http.StatusBadRequest, "too_small", i18n.Args{"px": lookmedia.MinSide})
	case errors.Is(err, lookmedia.ErrTooManyPixels):
		return NewRefusal(http.StatusRequestEntityTooLarge, "too_many_pixels")
	case errors.Is(err, lookmedia.ErrTooManyFrames):
		return NewRefusal(http.StatusRequestEntityTooLarge, "too_many_frames")
	case errors.Is(err, lookmedia.ErrAnimationTooLong):
		return NewRefusal(http.StatusBadRequest, "animation_too_long", i18n.Args{"seconds": lookmedia.MaxLoopSeconds})
	case errors.Is(err, lookmedia.ErrBadCrop):
		return NewRefusal(http.StatusBadRequest, "bad_crop", i18n.Args{"px": lookmedia.MinSide})
	default:
		return NewRefusal(http.StatusBadRequest, "not_image")
	}
}
