// Package todocreate reads a legacy to-do create's body before the hub relays it: whether it carries images, under the
// relay's own request-body limit.
//
//persona:layer library
package todocreate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
)

// Check reads a create's body under limit and reports whether it carries images, restoring the body unchanged for the
// relay. An empty or missing images array is an image-less create even when the caller supplied an operation ID, and
// malformed JSON takes the ordinary validation route. A body over the limit is answered 413 with the hub's too_large
// code instead of being read whole; any other read error is answered 400. ok is false when the request was answered and
// must not go on.
func Check(w http.ResponseWriter, r *http.Request, limit int64) (withImages, ok bool) {
	if r.Body == nil || r.Body == http.NoBody {
		return false, true
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	_ = r.Body.Close()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			apierr.WriteCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge,
				fmt.Errorf("request body is larger than %d bytes", tooLarge.Limit))
		} else {
			apierr.Write(w, http.StatusBadRequest, err)
		}
		return false, false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	var in struct {
		Images []json.RawMessage `json:"images"`
	}
	return json.Unmarshal(raw, &in) == nil && len(in.Images) > 0, true
}
