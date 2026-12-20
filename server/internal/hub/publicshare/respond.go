package publicshare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The response helpers below are the package-local equivalents of the root
// errors.go/body.go writers. They emit byte-identical apierr bodies so the HTTP
// and JSON behavior is unchanged by the move.

func writeJSON(w http.ResponseWriter, v any) { apierr.WriteJSON(w, v) }

func writeErrCode(w http.ResponseWriter, status int, code string, err error) {
	apierr.WriteCode(w, status, code, err)
}

func writeErr(w http.ResponseWriter, status int, err error) { apierr.Write(w, status, err) }

// decodeSiteJSON decodes one JSON value with a byte cap, matching root
// decodeJSONBody.
func decodeSiteJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}

// WriteBodyErr mirrors root writeBodyErr: an over-limit body gets the
// TooLarge code; any other decode error is a plain 400 carrying bad (the
// caller's localized message).
func WriteBodyErr(w http.ResponseWriter, err, bad error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeErrCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge,
			fmt.Errorf("request body is larger than %d bytes", tooLarge.Limit))
		return
	}
	writeErr(w, http.StatusBadRequest, bad)
}

// principalID returns the resolved principal id, or "" when absent.
func principalID(host Host, ctx context.Context) string {
	if id, _, _, ok := host.Principal(ctx); ok {
		return id
	}
	return ""
}

// sharingJSON decodes one strict JSON object with the same 64 KiB cap and error
// response as the root owner-subject helper.
func sharingJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeErrCode(w, 400, "invalid_request", i18n.Err("sharing.invalid_request"))
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErrCode(w, 400, "invalid_request", i18n.Err("sharing.invalid_request"))
		return false
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeErrCode(w, 400, "invalid_request", i18n.Err("sharing.invalid_request"))
		return false
	}
	return true
}
