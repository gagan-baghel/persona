package extmgr

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/telemetry"
)

// The web app's own timings (docs/web/web.md "Telemetry"): while this manager sends metrics to an OTLP Collector
// (internal/telemetry), the feature telemetry tells the apps so, and the web app posts what it measured of itself:
// page loads, its largest paint, its slowest interaction, long frames and layout shift, numbers only.
const (
	telemetryFeature    = "telemetry"
	webMeasuresMost     = 50       // measures in one request
	webMeasuresBodyMost = 16 << 10 // bytes in one request
)

// postWebTelemetry is POST /api/v1/telemetry/web: {"measures": [{"name": "lcp", "value": 1840}, …]}. Only the user's own
// apps send them (a full device, not a pairing token, not an extension). It says whether telemetry is on and how many
// measures were recorded; one with a name or a value telemetry.WebMeasure does not take is dropped.
func (h *Manager) postWebTelemetry(w http.ResponseWriter, r *http.Request) {
	who := principalOf(r.Context())
	if who.Role != roleFull || who.Extension != "" || who.Paired {
		writeErrCode(w, http.StatusForbidden, "permission_denied", errors.New("the apps' own measures come from the user's own apps"))
		return
	}
	var body extwire.WebTelemetry
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, webMeasuresBodyMost)).Decode(&body); err != nil ||
		len(body.Measures) > webMeasuresMost {
		writeErr(w, http.StatusBadRequest, errors.New(`body: {"measures": [{"name", "value"}…]}, at most 50, 16 KB`))
		return
	}
	if !telemetry.MetricsOn() {
		writeJSON(w, extwire.WebTelemetryReply{})
		return
	}
	recorded := 0
	for _, m := range body.Measures {
		if telemetry.WebMeasure(m.Name, m.Value) {
			recorded++
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, extwire.WebTelemetryReply{Enabled: true, Recorded: recorded})
}
