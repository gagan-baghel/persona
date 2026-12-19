package telemetry

import (
	"bytes"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// The manager and a node on the hub's machine read hub.json's "telemetry" object; nothing when there is none.
func TestHubBlock(t *testing.T) {
	dir := t.TempDir()
	if HubBlock(dir) != nil {
		t.Error("a block without hub.json")
	}
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(`{"token":"x","telemetry":{"`+envEndpoint+`":"`+collector+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := HubBlock(dir)[envEndpoint]; got != collector {
		t.Errorf("endpoint %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(`{"telemetry": 7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if HubBlock(dir) != nil {
		t.Error("a block from a telemetry value that is no object")
	}
}

// Names registered after Start (a manager's computers) are hidden from the very next export on, not some seconds
// later; a name hidden once stays hidden, through Names(nil), once the program's own names drop it, and in a later run.
func TestNamesAddToTheEgress(t *testing.T) {
	t.Cleanup(func() {
		namesMu.Lock()
		namesFrom, namesKept = nil, map[string]bool{}
		namesMu.Unlock()
	})
	own := []string{"studio-east"}
	r := &Run{names: func() []string { return own }}
	const line = "node studio-west went away from studio-east"
	if got := r.egressNow().Text(line); !strings.Contains(got, "studio-west") || strings.Contains(got, "studio-east") {
		t.Fatalf("before Names: %q", got)
	}
	Names(func() []string { return []string{"studio-west"} })
	if got := r.egressNow().Text(line); strings.Contains(got, "studio-west") {
		t.Errorf("a name registered after an export left in the next: %q", got)
	}
	Names(nil)
	own = nil
	if got := r.egressNow().Text(line); strings.Contains(got, "studio-west") || strings.Contains(got, "studio-east") {
		t.Errorf("a name hidden once left once it was taken back: %q", got)
	}
	if got := (&Run{}).egressNow().Text(line); strings.Contains(got, "studio-west") {
		t.Errorf("a name Names had last left in a later run: %q", got)
	}
}

// While logs are sent, the package-level log (most of a node's lines) leaves too, still written where it was; Stop
// puts it back.
func TestPackageLogIsObserved(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	var out bytes.Buffer
	before := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(before)
	r := Start("persona-node", "v1", map[string]string{envEndpoint: url}, nil, t.Logf)
	if r == nil {
		t.Fatal("did not start")
	}
	log.Printf("terminal close failed: exit status 1")
	r.Stop()
	if log.Writer() != &out {
		t.Error("Stop did not put the package-level log back")
	}
	if !strings.Contains(out.String(), "terminal close failed") {
		t.Errorf("the line was not written where the log writes: %q", out.String())
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if !bytes.Contains(bytes.Join(rc.bodies["/v1/logs"], nil), []byte("terminal close failed")) {
		t.Error("a package-level log line did not leave")
	}
}

// An extension's calls are counted and timed by extension, method and outcome; an id or a method naming a machine
// does not leave.
func TestExtensionCalls(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-manager", "v1", map[string]string{envEndpoint: url}, func() []string { return []string{machine} }, t.Logf)
	// methods as the extensions' host counts them: RPC methods, and the HTTP an extension relays (extmgr's httpRoute)
	methods := []string{"error_reports.deliver", "POST /api/v1/ext/{id}", "HTTP /models", "HTTP /api/v1/inbox", "HTTP /"}
	for i, m := range methods {
		ExtensionCall("sentry", m, time.Duration(i+1)*time.Millisecond, i == 1)
	}
	ExtensionCall(machine, "GET /api/v1/machines/"+machine, -1, false)
	r.Stop()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	calls, timed, left := int64(0), uint64(0), map[string]bool{}
	for _, body := range rc.bodies["/v1/metrics"] {
		if strings.Contains(string(body), machine) {
			t.Errorf("a machine's name left in an extension metric")
		}
		var req colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					switch m.Name {
					case metricExtensionCalls.name:
						for _, p := range m.GetSum().GetDataPoints() {
							calls += p.GetAsInt()
							for _, kv := range p.GetAttributes() {
								if kv.GetKey() == keyExtensionMethod.name {
									left[kv.GetValue().GetStringValue()] = true
								}
							}
						}
					case metricExtensionTime.name:
						for _, p := range m.GetHistogram().GetDataPoints() {
							timed += p.Count
						}
					}
				}
			}
		}
	}
	if calls != 6 || timed != 5 {
		t.Errorf("%d calls, %d timed; want 6, 5", calls, timed)
	}
	for _, m := range methods {
		if !left[m] {
			t.Errorf("method %q did not leave; left: %q", m, slices.Sorted(maps.Keys(left)))
		}
	}
}

// Each pull of a node's spans counts by what it got (persona.relay.outcome); a value that is not one of its four is
// not recorded.
func TestRelayPulls(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-manager", "v1", map[string]string{envEndpoint: url}, nil, t.Logf)
	for _, o := range []string{"ok", "ok", "empty", "refused", "error", "nothing"} {
		RelayPull(o)
	}
	r.Stop()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	got := map[string]int64{}
	for _, body := range rc.bodies["/v1/metrics"] {
		var req colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name != metricRelayPulls.name {
						continue
					}
					for _, p := range m.GetSum().GetDataPoints() {
						for _, kv := range p.GetAttributes() {
							if kv.GetKey() == keyRelayOutcome.name {
								got[kv.GetValue().GetStringValue()] += p.GetAsInt()
							}
						}
					}
				}
			}
		}
	}
	if want := map[string]int64{"ok": 2, "empty": 1, "refused": 1, "error": 1}; !maps.Equal(got, want) {
		t.Errorf("pulls by outcome %v, want %v", got, want)
	}
}

// The methods a caller chooses (the paths an extension relays) leave apart only up to extensionMostMethods per
// extension in a run; the rest are counted, as extensionOther, so trying paths does not grow the series without bound.
func TestExtensionMethodsAreBounded(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-manager", "v1", map[string]string{envEndpoint: url}, nil, t.Logf)
	const tried = extensionMostMethods + 6
	for i := range tried {
		ExtensionCall("sentry", "HTTP /page"+string(rune('a'+i/26))+string(rune('a'+i%26)), time.Millisecond, false)
	}
	ExtensionCall("lark", "HTTP /models", time.Millisecond, false) // another extension's methods are its own
	r.Stop()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	methods, calls := map[string]int64{}, int64(0)
	for _, body := range rc.bodies["/v1/metrics"] {
		var req colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name != metricExtensionCalls.name {
						continue
					}
					for _, p := range m.GetSum().GetDataPoints() {
						calls += p.GetAsInt()
						id, method := "", ""
						for _, kv := range p.GetAttributes() {
							switch kv.GetKey() {
							case keyExtension.name:
								id = kv.GetValue().GetStringValue()
							case keyExtensionMethod.name:
								method = kv.GetValue().GetStringValue()
							}
						}
						methods[id+" "+method] += p.GetAsInt()
					}
				}
			}
		}
	}
	if calls != tried+1 {
		t.Errorf("%d calls counted, want %d", calls, tried+1)
	}
	if len(methods) != extensionMostMethods+2 || methods["sentry "+extensionOther] != tried-extensionMostMethods ||
		methods["lark HTTP /models"] != 1 {
		t.Errorf("%d series (want %d), %d calls as %q (want %d)", len(methods), extensionMostMethods+2,
			methods["sentry "+extensionOther], extensionOther, tried-extensionMostMethods)
	}
}
