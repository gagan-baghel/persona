package archguard

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// otelEgressImports are the OpenTelemetry packages that send what a process records or add to it on their own: the SDK
// (its resource detectors add host.name, process.command_args and process.owner), the exporters, the bridges, the
// contrib instrumentation (otelhttp records url.full, url.query, user_agent.original and client.address) and the
// automatic instrumentation. Only internal/telemetry imports them: whatever it sends has gone through its allowlist and
// scrubbing first. The API packages (go.opentelemetry.io/otel, its trace, metric and log) send nothing by themselves.
var otelEgressImports = []string{
	"go.opentelemetry.io/otel/sdk",
	"go.opentelemetry.io/otel/exporters",
	"go.opentelemetry.io/otel/bridge",
	"go.opentelemetry.io/contrib",
	"go.opentelemetry.io/auto",
}

// telemetryHome is the one package tree that may import them.
const telemetryHome = "internal/telemetry"

// Only internal/telemetry imports the OpenTelemetry SDK, its exporters, bridges and contrib instrumentation, in the
// server module and in sdk/go, tests included: anywhere else a span, a metric or a log line could leave the process
// without the telemetry allowlist and its scrubbing.
func TestOTelSDKOnlyInTelemetry(t *testing.T) {
	files := serverGoFiles(t)
	for _, f := range scanGoFiles(t, filepath.Join("..", "..", "..", "sdk", "go")) {
		f.pkg = "../sdk/go/" + f.pkg // never under internal/telemetry
		files = append(files, f)
	}
	for _, p := range otelImportProblems(files) {
		t.Error(p)
	}
}

// otelImportProblems names every import of an egress package outside internal/telemetry.
func otelImportProblems(files []goFile) []string {
	var out []string
	for _, f := range files {
		if f.pkg == telemetryHome || strings.HasPrefix(f.pkg, telemetryHome+"/") {
			continue
		}
		for _, imp := range f.imports {
			if slices.ContainsFunc(otelEgressImports, func(p string) bool { return imp == p || strings.HasPrefix(imp, p+"/") }) {
				out = append(out, f.pkg+"/"+f.name+" imports "+imp+": only "+telemetryHome+" may import the "+
					"OpenTelemetry SDK, exporters, bridges or contrib instrumentation; record through its allowlisted "+
					"names instead")
			}
		}
	}
	return out
}

// The check catches each form: the SDK and its sub-packages, an exporter, contrib instrumentation, in production code
// and in tests, and lets the telemetry tree and the API packages through.
func TestOTelImportCheckCatchesEveryForm(t *testing.T) {
	files := []goFile{
		{pkg: "internal/hub", name: "a.go", imports: []string{"go.opentelemetry.io/otel/sdk/trace"}},
		{pkg: "internal/node", name: "b_test.go", test: true, imports: []string{"go.opentelemetry.io/otel/sdk"}},
		{pkg: "internal/extmgr", name: "c.go", imports: []string{"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"}},
		{pkg: "internal/hub/x", name: "d.go", imports: []string{"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"}},
		{pkg: "internal/telemetryx", name: "e.go", imports: []string{"go.opentelemetry.io/otel/sdk/metric"}},
		{pkg: "../sdk/go/wire", name: "f.go", imports: []string{"go.opentelemetry.io/otel/bridge/opencensus"}},
		{pkg: "internal/telemetry", name: "ok.go", imports: []string{"go.opentelemetry.io/otel/sdk/trace"}},
		{pkg: "internal/telemetry/export", name: "ok_test.go", test: true, imports: []string{"go.opentelemetry.io/otel/sdk/trace/tracetest"}},
		{pkg: "internal/hub", name: "api.go", imports: []string{"go.opentelemetry.io/otel", "go.opentelemetry.io/otel/trace", "go.opentelemetry.io/otel/sdkx"}},
	}
	var got []string
	for _, p := range otelImportProblems(files) {
		got = append(got, strings.Fields(p)[0])
	}
	want := []string{"internal/hub/a.go", "internal/node/b_test.go", "internal/extmgr/c.go", "internal/hub/x/d.go",
		"internal/telemetryx/e.go", "../sdk/go/wire/f.go"}
	if !slices.Equal(got, want) {
		t.Errorf("flagged %q, want %q", got, want)
	}
}
