package visual

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const maxRequestBytes = 128 * 1024

// HTTPHandler serves the full-credential write seam while using the same Agent helper as internal callers.
func HTTPHandler(storeAccessor func() platform.Store, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := r.Header.Get(assistantwire.RoleHeader)
		if role != "" && role != "full" {
			apierr.WriteCode(w, http.StatusForbidden, "todo_visual_full_credentials", errors.New("full credentials required"))
			return
		}
		var in Input
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
			apierr.WriteCode(w, http.StatusBadRequest, "todo_visual_invalid", errors.New("invalid visual request"))
			return
		}
		var store Store
		if storeAccessor != nil {
			if base := storeAccessor(); base != nil {
				store, _ = base.(Store)
			}
		}
		out, err := Put(r.Context(), store, r.PathValue("id"), in, now())
		if err == nil {
			apierr.WriteJSON(w, struct {
				Visual *assistantwire.TodoAdaptiveVisual `json:"visual"`
			}{Visual: out})
			return
		}
		switch {
		case errors.Is(err, ErrInvalid):
			apierr.WriteCode(w, http.StatusBadRequest, "todo_visual_invalid", err)
		case errors.Is(err, db.ErrTodoVisualSourceRevStale):
			apierr.WriteCode(w, http.StatusConflict, "todo_visual_stale", err)
		case errors.Is(err, db.ErrTodoNotFound):
			apierr.WriteCode(w, http.StatusNotFound, "todo_not_found", err)
		case errors.Is(err, ErrStoreUnavailable):
			apierr.WriteCode(w, http.StatusServiceUnavailable, "todo_visual_store_unavailable", err)
		default:
			apierr.Write(w, http.StatusInternalServerError, err)
		}
	}
}
