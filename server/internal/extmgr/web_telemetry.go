package extmgr

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/telemetry"
	"github.com/nwverse/persona/server/internal/telemetry/webindex"
)

// The web app's own timings and spans (docs/web/web.md "Telemetry"): while this manager sends metrics to an OTLP
// Collector (internal/telemetry), the feature telemetry tells the apps so, and the web app posts what it measured of
// itself: page loads, its largest paint, its slowest interaction, long frames and layout shift, numbers only. While it
// sends traces and its sampler keeps any, the feature telemetry_rum tells the web app to post its own spans too: its
// page views, operations, requests and long frames, which leave in the same traces as the hub's.
const (
	telemetryFeature    = "telemetry"
	telemetryRUMFeature = "telemetry_rum"
	webMeasuresMost     = 50       // measures in one request
	webSpansMost        = 30       // spans in one request
	webSpansPerMinute   = 600      // spans one device sends in a minute; the rest are dropped
	webMeasuresBodyMost = 16 << 10 // bytes in one request
)

// postWebTelemetry is POST /api/v1/telemetry/web: {"measures": [{"name": "lcp", "value": 1840}, …]} or {"spans": […]}.
// Only the user's own apps send them (a full device, not a pairing token, not an extension). It says whether telemetry
// is on, how many measures or spans were recorded, the share of its operations the page traces (trace_ratio), and
// whether the device sent more spans this minute than are taken (throttled). A measure with a name or a value
// telemetry.WebMeasure does not take is dropped, as is a span telemetry.WebSpans does not take; {"spans": []} only
// asks for the ratio.
func (h *Manager) postWebTelemetry(w http.ResponseWriter, r *http.Request) {
	who := principalOf(r.Context())
	if who.Role != roleFull || who.Extension != "" || who.Paired {
		writeErrCode(w, http.StatusForbidden, "permission_denied", errors.New("the apps' own measures come from the user's own apps"))
		return
	}
	var body extwire.WebTelemetry
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, webMeasuresBodyMost)).Decode(&body); err != nil ||
		len(body.Measures) > webMeasuresMost || len(body.Spans) > webSpansMost {
		writeErr(w, http.StatusBadRequest, errors.New(`body: {"measures": [{"name", "value"}…]}, at most 50, or {"spans": […]}, at most 30; 16 KB`))
		return
	}
	ratio := telemetry.TraceRatio()
	if !telemetry.MetricsOn() && ratio <= 0 {
		writeJSON(w, extwire.WebTelemetryReply{})
		return
	}
	reply := extwire.WebTelemetryReply{Enabled: true, TraceRatio: ratio}
	for _, m := range body.Measures {
		if telemetry.WebMeasure(m.Name, m.Value) {
			reply.Recorded++
		}
	}
	if len(body.Spans) > 0 && ratio > 0 {
		taken := h.webSpans.take(who.Hub+"/"+who.ID, len(body.Spans), time.Now())
		reply.Throttled = taken < len(body.Spans)
		reply.Recorded += telemetry.WebSpans(body.Spans[:taken], webSources)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, reply)
}

// webSources names the source file a position in one of the web app's script files falls in, for its long frames: the
// index the release built into this program (webindex).
var webSources telemetry.WebSource = webindex.Source

// webSpanBudget is each device's spans in the current minute: at most webSpansPerMinute are taken.
type webSpanBudget struct {
	mu     sync.Mutex
	minute int64
	sent   map[string]int // by device
}

// take says how many of n spans the device may still send in now's minute, and counts them as sent.
func (b *webSpanBudget) take(device string, n int, now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := now.Unix() / 60; m != b.minute || b.sent == nil {
		b.minute, b.sent = m, map[string]int{} // a new minute: every device starts again
	}
	n = min(n, max(webSpansPerMinute-b.sent[device], 0))
	b.sent[device] += n
	return n
}
