package attentionmetrics

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Handler serves the manager-owned, full-credential read. The hub relay's route scope is the outer
// gate; this role check also rejects read-only/extension requests when the handler is mounted directly.
func Handler(store func() any, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if role := r.Header.Get(assistantwire.RoleHeader); role != "" && role != "full" {
			apierr.Write(w, http.StatusForbidden, errors.New("attention metrics require full credentials"))
			return
		}
		at := time.Now().UTC()
		if now != nil {
			at = now()
		}
		var current any
		if store != nil {
			current = store()
		}
		answer := Read(r.Context(), current, at)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(answer)
	}
}
