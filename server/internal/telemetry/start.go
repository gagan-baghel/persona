package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/global"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/nwverse/persona/server/internal/errreport"
)

const (
	// scopeName is the one instrumentation scope everything sent carries.
	scopeName = "persona"
	// exportTimeout bounds one export; stopTimeout bounds the last flush when a program stops.
	exportTimeout = 10 * time.Second
	stopTimeout   = 3 * time.Second
	// errorEvery is how often an export failure is logged at most: an unreachable Collector is said once in a while,
	// not on every attempt.
	errorEvery = 10 * time.Minute
)

// Run is telemetry running in one program. A nil *Run is telemetry off; Stop does nothing then.
type Run struct {
	program string
	res     *resource.Resource
	names   func() []string
	logf    func(string, ...any)

	egressMu sync.Mutex
	egress   *Egress
	hidden   map[string]bool // every name the egress hid in this run: never fewer, records still queued may carry one
	logTee   *errreport.Tee  // the package-level log while Start observes it, nil while not

	tracer trace.Tracer           // nil: traces off
	ratio  float64                // the share of traces the sampler keeps of those it starts (settings.rootRatio)
	spans  sdktrace.SpanProcessor // the batch spans leave in: the program's own and the web app's (web.go)
	webRes *resource.Resource     // the web app's spans' (web.go), nil while traces are off
	logger otellog.Logger         // nil: logs off
	inst   *instruments           // nil: metrics off
	stops  []func(context.Context) error
	sends  sends // the hub's sends in flight, as spans (sends.go)
	// requests: each device's traced requests this minute (requests.go)
	requests requestBudget
	nodes    nodeResources // the resources the spans pulled from nodes leave under (nodespans.go)

	// relayOnly: a node's spans leave only through its manager (StartNode, relay.go), as it has no Collector of its own
	relayOnly bool

	errMu   sync.Mutex
	errLast time.Time
}

// current is the program's running telemetry, nil while off.
var current atomic.Pointer[Run]

// namesFrom is a part of the program that knows more names to hide than Start was given (Names), nil while none;
// namesKept are those parts that were taken back gave last.
var (
	namesMu   sync.Mutex
	namesFrom func() []string
	namesKept = map[string]bool{}
)

// Names adds the names f gives to those free text hides, read again for each export: a part of the program that
// learns of computers after Start (a manager's extensions, which see every computer). nil stops asking; the names the
// part gave last stay hidden until the program ends, as records still queued may carry them.
func Names(f func() []string) {
	namesMu.Lock()
	last := namesFrom
	namesMu.Unlock()
	var kept []string
	if last != nil {
		kept = last() // outside the lock: f takes its own
	}
	namesMu.Lock()
	defer namesMu.Unlock()
	for _, n := range kept {
		namesKept[n] = true
	}
	namesFrom = f
}

// namesNow are the names Names has: those its part gives now and those kept.
func namesNow() []string {
	namesMu.Lock()
	f, names := namesFrom, slices.Collect(maps.Keys(namesKept))
	namesMu.Unlock()
	if f != nil {
		names = append(names, f()...)
	}
	return names
}

// Start starts sending for program ("persona-hub", "persona-manager" or "persona-node") at version when the
// environment or block names an OTLP endpoint (settings.go); otherwise it does nothing and returns nil, and the
// program pays for nothing. names gives the program's own names of machines, hosts and users for the egress to hide,
// besides this machine's host and user names; it may be nil, and it is called for each export, never from a logging
// call. logf says once what was started, never an endpoint or a header. While logs are sent, the package-level log
// is observed too (log.Printf: a node logs mostly so), still writing where it wrote; Stop puts it back.
func Start(program, version string, block map[string]string, names func() []string, logf func(string, ...any)) *Run {
	return start(program, version, block, names, logf, false)
}

// StartNode is Start for a node ("persona-node"), whose spans may also leave through its manager (relay.go): its
// tracer runs with no Collector of its own too, and only ever continues a sampled parent, as a node starts no trace of
// its own. What else Start sends (metrics, logs) still needs the node's own Collector.
func StartNode(version string, block map[string]string, logf func(string, ...any)) *Run {
	return start(nodeProgram, version, block, nil, logf, true)
}

func start(program, version string, block map[string]string, names func() []string, logf func(string, ...any), node bool) *Run {
	s := newSettings(block, os.Getenv)
	if !node {
		configureTunnel(s) // the apps' Sentry SDK envelopes (envelope.go), whether or not OTLP is sent
	}
	direct := s.configured()
	if direct && !s.protocol() {
		logf("telemetry: off: only the http/protobuf OTLP protocol is sent; %s asks for another", envProtocol)
		direct = false
	}
	if !direct && !node {
		return nil
	}
	r := &Run{program: program, names: names, logf: logf}
	id := make([]byte, 8)
	_, _ = rand.Read(id) // crypto/rand.Read never fails
	r.res = r.resource(program, version, hex.EncodeToString(id), s)
	ctx := context.Background()
	var on []string
	var next sdktrace.SpanExporter // the Collector's, nil while it takes none
	if u := s.endpoint(traces); direct && u != "" {
		exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(u), otlptracehttp.WithHeaders(s.headers(traces)),
			otlptracehttp.WithTimeout(exportTimeout))
		if r.started(traces, err) {
			next, on = exp, append(on, traces.lower)
		}
	}
	if next != nil || node {
		sampler := s.sampler()
		if node { // a node's spans go through its manager while it asks (relay.go), and only continue a sampled parent
			r.relayOnly = next == nil
			next = relayExporter{next: next, relay: nodeRelay}
			sampler = sdktrace.ParentBased(sdktrace.NeverSample())
		}
		r.spans = sdktrace.NewBatchSpanProcessor(spanExporter{next: next, run: r})
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(r.spans), sdktrace.WithSampler(sampler),
			sdktrace.WithResource(r.res))
		otel.SetTracerProvider(tp)
		r.tracer, r.stops = tp.Tracer(scopeName), append(r.stops, tp.Shutdown)
		// the web app's spans leave under their own name, the same version (it is published with the programs) and
		// no instance: they are no run of this program
		r.ratio, r.webRes = s.rootRatio(), r.resource(webProgram, version, "", s)
	}
	if u := s.endpoint(metrics); direct && u != "" {
		exp, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(u), otlpmetrichttp.WithHeaders(s.headers(metrics)),
			otlpmetrichttp.WithTimeout(exportTimeout))
		if r.started(metrics, err) {
			mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(r.res), sdkmetric.WithReader(
				sdkmetric.NewPeriodicReader(metricExporter{Exporter: exp, run: r}, sdkmetric.WithInterval(s.interval()))))
			otel.SetMeterProvider(mp)
			r.inst, r.stops, on = newInstruments(mp.Meter(scopeName)), append(r.stops, mp.Shutdown), append(on, metrics.lower)
		}
	}
	if u := s.endpoint(logs); direct && u != "" && r.logsResource() {
		exp, err := otlploghttp.New(ctx, otlploghttp.WithEndpointURL(u), otlploghttp.WithHeaders(s.headers(logs)),
			otlploghttp.WithTimeout(exportTimeout))
		if r.started(logs, err) {
			lp := sdklog.NewLoggerProvider(sdklog.WithResource(r.res),
				sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter{next: exp, run: r})))
			global.SetLoggerProvider(lp)
			r.logger, r.stops, on = lp.Logger(scopeName), append(r.stops, lp.Shutdown), append(on, logs.lower)
		}
	}
	if len(on) == 0 && !r.relayOnly {
		return nil
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(r.exportFailed))
	current.Store(r)
	if r.logger != nil || r.inst != nil || r.tracer != nil {
		errreport.ObserveLines(r.line) // the program's log lines, its traffic totals and its sends among them
	}
	if _, teed := log.Writer().(*errreport.Tee); r.logger != nil && !teed {
		r.logTee = &errreport.Tee{W: log.Writer()}
		log.SetOutput(r.logTee)
	}
	if len(on) > 0 {
		logf("telemetry: sending %s to the OTLP Collector", strings.Join(on, ", "))
	}
	if node {
		logf("telemetry: a node's spans go through its manager while it asks for them")
	}
	return r
}

// started says whether sig's exporter could be made, and logs why not.
func (r *Run) started(sig signal, err error) bool {
	if err != nil {
		r.logf("telemetry: %s off: %v", sig.lower, NewEgress(baseNames()...).Text(err.Error()))
	}
	return err == nil
}

// Stop sends what is still queued, for at most stopTimeout, and stops sending.
func (r *Run) Stop() {
	if r == nil {
		return
	}
	errreport.ObserveLines(nil)
	current.CompareAndSwap(r, nil)
	if r.logTee != nil && log.Writer() == r.logTee { // unless it was set since
		log.SetOutput(r.logTee.W)
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	for _, stop := range r.stops {
		_ = stop(ctx) // nothing left to tell: the program is stopping
	}
}

// resource is what program says of itself on everything it sends, and nothing else: no detector runs. An empty
// instance leaves none.
func (r *Run) resource(program, version, instance string, s settings) *resource.Resource {
	e := NewEgress(baseNames()...)
	var attrs []attribute.KeyValue
	for _, kv := range [][2]string{{keyServiceName.name, program}, {keyServiceVersion.name, version},
		{keyEnvironment.name, s.resource()[keyEnvironment.name]}, {keyInstance.name, instance}} {
		if e.String(kv[0], kv[1]) {
			attrs = append(attrs, attribute.String(kv[0], kv[1]))
		}
	}
	return resource.NewSchemaless(attrs...)
}

// logsResource says whether the log records would carry only the resource: the SDK merges OTEL_RESOURCE_ATTRIBUTES
// and OTEL_SERVICE_NAME into a log record's resource, and an exporter cannot take a key out of it again. Spans and
// metrics have theirs replaced on the way out (export.go).
func (r *Run) logsResource() bool {
	merged, err := resource.Merge(resource.Environment(), r.res)
	if err == nil && merged.Equal(r.res) {
		return true
	}
	var extra []string
	if err == nil {
		for _, kv := range merged.Attributes() {
			if v, ok := r.res.Set().Value(kv.Key); !ok || v.Emit() != kv.Value.Emit() {
				extra = append(extra, string(kv.Key))
			}
		}
	}
	slices.Sort(extra)
	r.logf("telemetry: logs off: the environment adds resource attributes telemetry does not send (%s)",
		NewEgress(baseNames()...).Text(strings.Join(extra, " ")))
	return false
}

// egressNow is the egress for an export: the names are read again each time, so a computer is hidden from the first
// export after it is known, and every name hidden once stays hidden; it is built again only when one was added.
func (r *Run) egressNow() *Egress {
	names := append(baseNames(), namesNow()...)
	if r.names != nil {
		names = append(names, r.names()...)
	}
	r.egressMu.Lock()
	defer r.egressMu.Unlock()
	if r.hidden == nil {
		r.hidden = map[string]bool{}
	}
	grown := r.egress == nil
	for _, n := range names {
		if n != "" && !r.hidden[n] {
			r.hidden[n], grown = true, true
		}
	}
	if grown {
		r.egress = NewEgress(slices.Sorted(maps.Keys(r.hidden))...)
	}
	return r.egress
}

// exportFailed logs an export failure at most every errorEvery, scrubbed.
func (r *Run) exportFailed(err error) {
	r.errMu.Lock()
	quiet := time.Since(r.errLast) < errorEvery
	if !quiet {
		r.errLast = time.Now()
	}
	r.errMu.Unlock()
	if !quiet && !errors.Is(err, context.Canceled) {
		r.logf("telemetry: sending failed (said again at most every %s): %s", errorEvery, r.egressNow().Text(err.Error()))
	}
}

// baseNames are this machine's names: its host name and its user's, which free text never carries out.
func baseNames() []string {
	var names []string
	if host, err := os.Hostname(); err == nil {
		names = append(names, host)
	}
	if home, err := os.UserHomeDir(); err == nil {
		names = append(names, filepath.Base(home))
	}
	if u, err := user.Current(); err == nil {
		names = append(names, u.Username, u.Name)
	}
	return names
}

// meterOf is the running telemetry's instruments, nil while metrics are off.
func meterOf() *instruments {
	if r := current.Load(); r != nil {
		return r.inst
	}
	return nil
}
