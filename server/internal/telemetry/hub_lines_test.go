package telemetry

import (
	"bytes"
	"io"
	"log"
	"testing"

	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/nwverse/persona/server/internal/errreport"
)

// A hub running in slots writes its lines after "[slot a] " and before the time stamp (hub_edge.go's slotLogger):
// with OTLP on, its traffic totals still become points in what it exports (its sends' times come from SendPhase).
func TestSlotHubLinesBecomeMetricPoints(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-hub", "v1", map[string]string{envEndpoint: url}, nil, t.Logf)
	if r == nil {
		t.Fatal("did not start")
	}
	hub := log.New(&errreport.Tee{W: io.Discard}, "[slot a] ", log.LstdFlags)
	hub.Printf(`INFO traffic minute=2026-12-18T10:00:00Z identity=9f86d081 registration=none platform=ios source=app ` +
		`platform_basis=client-hello source_basis=header route="GET /api/v1/agents/{id}" event=http action=completed ` +
		`status=200 count=3 body_bytes=120 max_body_bytes=80 elapsed_ms=45`)
	r.Stop()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	requests := int64(0)
	for _, body := range rc.bodies["/v1/metrics"] {
		var req colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		points := 0
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					for _, p := range m.GetSum().GetDataPoints() {
						points++
						if m.Name == metricRequests.name {
							requests += p.GetAsInt()
						}
					}
					points += len(m.GetHistogram().GetDataPoints())
				}
			}
		}
		if points == 0 {
			t.Errorf("an export of %d bytes carries no point", len(body))
		}
	}
	for _, body := range rc.bodies["/v1/logs"] {
		if bytes.Contains(body, []byte("traffic minute=")) {
			t.Error("a totals line went out as a log record too")
		}
	}
	if requests != 3 {
		t.Errorf("%d requests reached the Collector, want 3 (%d metric exports)", requests, len(rc.bodies["/v1/metrics"]))
	}
}

// With nothing recorded, no metric export is sent: not one with the resource alone every interval.
func TestNoPointsNoMetricExport(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-hub", "v1", map[string]string{envEndpoint: url}, nil, t.Logf)
	if r == nil {
		t.Fatal("did not start")
	}
	r.Stop()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if n := len(rc.bodies["/v1/metrics"]); n != 0 {
		t.Errorf("%d metric exports with nothing recorded", n)
	}
}
