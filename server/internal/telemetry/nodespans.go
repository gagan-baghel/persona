package telemetry

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/nwverse/persona/server/internal/proto"
)

// The spans a node keeps for its manager (proto.MethodTelemetrySpans): its part of a send (node.go) on a computer that
// may have no Collector of its own. The manager pulls them over the connection it already has (devices'
// node_spans.go), takes only those continuing a trace it handed that computer, and sends them here. Each leaves with
// the node's own trace, span and parent ids and times, under service.name persona-node and the version the node
// reported, through the same egress as the program's own spans (export.go). A span that breaks a rule below is
// dropped whole; an attribute a node's span does not carry, or whose value does not fit, is left out. The manager
// adds persona.node.machine (NodeMachine), which tells one computer's spans from another's and names none.
const (
	// a pulled span starts no earlier than pulledPast before it is taken (the node keeps it until the next pull, and a
	// send it times may take a while) and no later than pulledAhead after (the computer's clock may run a little fast);
	// it lasts pulledLongest at most
	pulledPast    = 15 * time.Minute
	pulledAhead   = time.Minute
	pulledLongest = 10 * time.Minute
	// pulledText is the most characters a pulled span's string attribute has
	pulledText = 64
	// pulledVersions is how many node versions a run keeps a resource for; a span of another version leaves without one
	pulledVersions = 32
)

var (
	// pulledNames are the names a pulled span may have: the node's part of a send
	pulledNames = []string{spanNode}
	// pulledKinds and pulledCodes are a pulled span's kind and status as OpenTelemetry has them
	pulledKinds = map[proto.RelaySpanKind]trace.SpanKind{proto.RelaySpanInternal: trace.SpanKindInternal,
		proto.RelaySpanServer: trace.SpanKindServer, proto.RelaySpanClient: trace.SpanKindClient,
		proto.RelaySpanProducer: trace.SpanKindProducer, proto.RelaySpanConsumer: trace.SpanKindConsumer}
	pulledCodes = map[proto.RelaySpanStatus]codes.Code{proto.RelayStatusOK: codes.Ok, proto.RelayStatusError: codes.Error,
		proto.RelayStatusUnset: codes.Unset}
	// pulledPhases are the integer attributes a pulled span may carry, each from 0 to pulledLongest in milliseconds:
	// the phases of a send (node.go); pulledStrings the string ones: how the send ended and the way it went in. No
	// boolean is a node span's: every one is left out.
	pulledPhases  = slices.Collect(maps.Values(nodePhaseKeys))
	pulledStrings = []key{keySendOutcome, keyNodeRoute}
)

// NodeMachine tells one computer's pulled spans from another's (persona.node.machine): the first 8 bytes, in hex, of
// an HMAC-SHA256 of its machine id under a key only its manager has, so it names no computer and only that key leads
// back to one. The zero NodeMachine tells none apart: the spans leave without it.
type NodeMachine struct{ tag string }

// NodeMachineOf is machine's NodeMachine under key; the zero one without a key or a machine.
func NodeMachineOf(key []byte, machine string) NodeMachine {
	if len(key) == 0 || machine == "" {
		return NodeMachine{}
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(machine))
	return NodeMachine{tag: hex.EncodeToString(mac.Sum(nil)[:8])}
}

// NodeSpans sends those of spans, pulled from the node of one computer, that keep the rules, while traces are sent,
// and says how many: version is the one the node reported (node.info), machine tells that computer's spans apart.
// The caller takes only spans continuing a trace it handed that computer; this checks everything else.
func NodeSpans(spans []proto.RelaySpan, version string, machine NodeMachine) int {
	r := current.Load()
	if r == nil || r.tracer == nil || len(spans) == 0 {
		return 0
	}
	res, now, sent := r.nodes.of(r.res, version), time.Now(), 0
	for _, p := range spans {
		if s, ok := pulledSpan(p).span(res, machine, now); ok {
			r.spans.OnEnd(s)
			sent++
		}
	}
	return sent
}

// pulledSpan is one span a node kept for its manager, as the manager pulled it.
type pulledSpan proto.RelaySpan

// span is p as it is sent, taken at now; false when it breaks a rule: an id that is not lowercase hex or is all zeros,
// no parent, a name, kind or status outside their sets, an end before its start, a start out of the window, a length
// over pulledLongest.
func (p pulledSpan) span(res *resource.Resource, machine NodeMachine, now time.Time) (sdktrace.ReadOnlySpan, bool) {
	tid, terr := trace.TraceIDFromHex(string(p.TraceID))
	sid, serr := trace.SpanIDFromHex(string(p.SpanID))
	pid, perr := trace.SpanIDFromHex(string(p.ParentID))
	kind, kindOK := pulledKinds[p.Kind]
	code, codeOK := pulledCodes[p.Status]
	if terr != nil || serr != nil || perr != nil || !kindOK || !codeOK || !slices.Contains(pulledNames, p.Name) {
		return nil, false
	}
	start, end := time.Unix(0, p.Start), time.Unix(0, p.End)
	if end.Before(start) || end.Sub(start) > pulledLongest || start.Before(now.Add(-pulledPast)) ||
		start.After(now.Add(pulledAhead)) {
		return nil, false
	}
	return tracetest.SpanStub{
		Name:                 p.Name,
		SpanContext:          trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}),
		Parent:               trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: pid, TraceFlags: trace.FlagsSampled}),
		SpanKind:             kind,
		StartTime:            start,
		EndTime:              end,
		Attributes:           p.attributes(machine),
		Status:               sdktrace.Status{Code: code},
		Resource:             res,
		InstrumentationScope: instrumentation.Scope{Name: scopeName},
	}.Snapshot(), true
}

// attributes are those of p's a node's span carries and whose values fit, and machine's tag.
func (p pulledSpan) attributes(machine NodeMachine) []attribute.KeyValue {
	var out []attribute.KeyValue
	for _, name := range slices.Sorted(maps.Keys(p.Ints)) {
		if v := p.Ints[name]; slices.Contains(pulledPhases, name) && v >= 0 && v <= pulledLongest.Milliseconds() {
			out = append(out, attribute.Int64(name, v))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Strings)) {
		v := p.Strings[name]
		if i := slices.IndexFunc(pulledStrings, func(k key) bool { return k.name == name }); i >= 0 &&
			utf8.RuneCountInString(v) <= pulledText && pulledStrings[i].fits(v) {
			out = append(out, attribute.String(name, v))
		}
	}
	if machine.tag != "" {
		out = append(out, attribute.String(keyNodeMachine.name, machine.tag))
	}
	return out
}

// nodeResources are the resources pulled spans leave under, one per node version, each made when first needed:
// service.name persona-node, the node's version when the egress takes it, the program's environment, and no instance
// (a pulled span is no run of this program). The zero value has none yet.
type nodeResources struct {
	mu        sync.Mutex
	byVersion map[string]*resource.Resource
}

// of is the resource of a node of version, taking its environment from own, the program's resource. Past
// pulledVersions versions a new one gets the resource without a version.
func (n *nodeResources) of(own *resource.Resource, version string) *resource.Resource {
	n.mu.Lock()
	defer n.mu.Unlock()
	if res, ok := n.byVersion[version]; ok {
		return res
	}
	if n.byVersion == nil {
		n.byVersion = map[string]*resource.Resource{}
	}
	if len(n.byVersion) >= pulledVersions {
		if res, ok := n.byVersion[""]; ok {
			return res
		}
		version = ""
	}
	attrs := []attribute.KeyValue{attribute.String(keyServiceName.name, nodeProgram)}
	if NewEgress(baseNames()...).String(keyServiceVersion.name, version) {
		attrs = append(attrs, attribute.String(keyServiceVersion.name, version))
	}
	if env, ok := own.Set().Value(attribute.Key(keyEnvironment.name)); ok {
		attrs = append(attrs, attribute.String(keyEnvironment.name, env.AsString()))
	}
	res := resource.NewSchemaless(attrs...)
	n.byVersion[version] = res
	return res
}

// has says whether res is one of the resources pulled spans leave under.
func (n *nodeResources) has(res *resource.Resource) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, r := range n.byVersion {
		if r == res {
			return true
		}
	}
	return false
}
