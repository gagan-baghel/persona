package overviewdigest

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/attentionmetrics"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Source is the root package's wiring seam: the assistant *Service implements it by loading the hydrated todo
// list (board projection + asks + categories + directions) and the schedule tasks, then mapping them into the
// DTOs. The component never imports the assistant root, so there is no import cycle.
type Source interface {
	OverviewDigestInput(ctx context.Context) (assistantwire.OverviewDigestInput, error)
}

// Register installs the Overview's two manager-owned read routes through the root's existing routing seam.
// Keeping the pair here holds the assistant root flat while both handlers retain their own application packages.
func Register(src Source, handle func(string, http.HandlerFunc), store func() any, now func() time.Time) {
	handle(assistantwire.RouteOverviewDigest, Handler(src))
	handle(assistantwire.RouteAttentionMetrics, attentionmetrics.Handler(store, now))
}

// Handler returns the read-only HTTP handler for GET /api/v1/assistant/overview-digest. The hub authenticates and
// relays the route like every other assistant route; this handler only parses the axis/limit query, asks the
// source for its wired signals and writes the deterministic digest. It never mutates state.
func Handler(src Source) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		in, err := src.OverviewDigestInput(r.Context())
		if err != nil {
			writeDigestError(w, http.StatusServiceUnavailable, "overview_digest_unavailable", err.Error())
			return
		}
		q := r.URL.Query()
		in.Axis = NormalizeAxis(q.Get("axis"))
		if limit := ParseLimit(q.Get("limit")); limit > 0 {
			in.TopNLimit = limit
		}
		if in.Now.IsZero() {
			in.Now = time.Now().UTC()
		}
		digest := Build(in)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(digest)
	}
}

// writeDigestError writes the small error envelope the web client reads for a failed digest read. The route is
// owner-only behind the hub's auth; a source failure is a 503 so the web keeps its last good digest / shows the
// section's retry state.
func writeDigestError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
