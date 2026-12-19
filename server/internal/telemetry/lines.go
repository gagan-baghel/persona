package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"

	"github.com/nwverse/persona/server/internal/errreport"
)

// line takes one message the program logged (its time stamp cut off), as errreport.ObserveLines hands it over: it
// becomes a log record (ERROR when errreport counts it an error, INFO otherwise), but a totals line goes to the metrics
// instead while they are sent (a send's timings come straight from the hub, SendPhase). It runs inside the logging call, under the
// logger's lock: it never logs, blocks or asks the program for its names. The record's text is scrubbed on the way out
// (logExporter), not here.
func (r *Run) line(message string) {
	if r.inst != nil && r.inst.totals(message) {
		return // a totals line goes out as the metrics it adds to, not as a log record too
	}
	if r.logger == nil {
		return
	}
	var rec otellog.Record
	now := time.Now()
	rec.SetTimestamp(now)
	rec.SetObservedTimestamp(now)
	rec.SetSeverity(otellog.SeverityInfo)
	if errreport.IsErrorLine(message) {
		rec.SetSeverity(otellog.SeverityError)
	}
	rec.SetBody(attribute.StringValue(message))
	r.logger.Emit(context.Background(), rec)
}
