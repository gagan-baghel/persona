package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/errreport"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/telemetry"
)

const (
	spansTrace   = "4bf92f3577b34da6a3ce929d0e0e4736"
	spansParent  = "00f067aa0ba902b7"
	spansHandedT = "00-" + spansTrace + "-" + spansParent + "-01"
	otherTrace   = "5bf92f3577b34da6a3ce929d0e0e4737"
)

// tracesOn sends traces to a Collector that takes everything until the test ends, so the manager asks its nodes.
func tracesOn(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(srv.Close)
	r := telemetry.Start("persona-manager", "v2.0.0", map[string]string{
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": srv.URL + "/v1/traces", "OTEL_TRACES_SAMPLER": "always_on"}, nil, t.Logf)
	if r == nil || telemetry.TraceRatio() <= 0 {
		t.Fatal("traces not sent")
	}
	t.Cleanup(r.Stop)
}

// spanOf is message.node under the hub's send in trace, as a node keeps it for its manager.
func spanOf(trace, id string, start time.Time) proto.RelaySpan {
	return proto.RelaySpan{TraceID: proto.RelayTraceID(trace), SpanID: proto.RelaySpanID(id), ParentID: spansParent,
		Name: "message.node", Kind: proto.RelaySpanServer, Start: start.UnixNano(),
		End: start.Add(300 * time.Millisecond).UnixNano(), Status: proto.RelayStatusOK}
}

// A span is taken only for a trace handed to that computer in the last ten minutes, and only with a parent; a
// computer has 256 traces at once (the one that expires first goes); each computer takes 600 a minute and all of them
// 3000, again from the next minute.
func TestNodeSpanRelayTakes(t *testing.T) {
	now := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	var r nodeSpanRelay
	r.handed("box", spansHandedT, now)
	r.handed("box", "not a traceparent", now)
	s := spanOf(spansTrace, "b7ad6b7169203331", now)
	noParent := s
	noParent.ParentID = ""
	spans := []proto.RelaySpan{s, spanOf(otherTrace, "b7ad6b7169203332", now), noParent}
	if kept, unhanded, throttled := r.take("box", spans, now); len(kept) != 1 || kept[0].SpanID != s.SpanID || unhanded != 2 || throttled != 0 {
		t.Errorf("took %v, left %d unhanded and %d throttled", kept, unhanded, throttled)
	}
	if kept, unhanded, _ := r.take("mini", spans[:1], now); len(kept) != 0 || unhanded != 1 {
		t.Error("a span taken from a computer its trace was not handed to")
	}
	if kept, _, _ := r.take("box", spans[:1], now.Add(nodeTraceKeep)); len(kept) != 0 {
		t.Error("a span taken for a trace handed ten minutes ago")
	}

	for i := range nodeTracesMost + 1 {
		r.handed("mini", fmt.Sprintf("00-%032x-%s-01", i+1, spansParent), now.Add(time.Duration(i)*time.Millisecond))
	}
	if got := len(r.traces["mini"]); got != nodeTracesMost {
		t.Errorf("mini has %d traces, want %d", got, nodeTracesMost)
	}
	if _, ok := r.traces["mini"][fmt.Sprintf("%032x", 1)]; ok {
		t.Error("the trace that expires first was kept past the cap")
	}

	var limits nodeSpanRelay
	many := make([]proto.RelaySpan, nodeSpansAllPerMinute)
	for i := range many {
		many[i] = s
	}
	limits.handed("box", spansHandedT, now)
	if kept, _, throttled := limits.take("box", many[:nodeSpansPerMinute+10], now); len(kept) != nodeSpansPerMinute || throttled != 10 {
		t.Errorf("one computer took %d in a minute, %d throttled", len(kept), throttled)
	}
	for i := range 5 {
		machine := fmt.Sprintf("m%d", i)
		limits.handed(machine, spansHandedT, now)
		limits.take(machine, many[:nodeSpansPerMinute], now)
	}
	if limits.all != nodeSpansAllPerMinute {
		t.Errorf("all took %d in a minute, want %d", limits.all, nodeSpansAllPerMinute)
	}
	if kept, _, _ := limits.take("box", many[:1], now.Add(time.Minute)); len(kept) != 1 {
		t.Error("nothing taken in the next minute")
	}
}

// spanNode is a node that keeps spans for its manager: each telemetry.spans call takes the next answer.
type spanNode struct {
	mu      sync.Mutex
	refuse  bool // every telemetry.spans call is answered with an error
	answers []proto.RelaySpans
	asked   int
	traced  int // calls that carried a trace
}

// connect makes m connected to n, announcing what it announces, without running m.
func (n *spanNode) connect(t *testing.T, m *Machine, capabilities ...string) {
	t.Helper()
	managerSide, nodeSide := net.Pipe()
	manager, node := rpc.New("m", managerSide), rpc.New("n", nodeSide)
	node.AcceptTrace = true
	node.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if method != proto.MethodTelemetrySpans {
			return nil, errors.New("unknown method " + method)
		}
		n.asked++
		if n.refuse {
			return nil, errors.New("not now")
		}
		if rpc.CallerTrace(ctx) != "" {
			n.traced++
		}
		if len(n.answers) == 0 {
			return proto.RelaySpans{Spans: []proto.RelaySpan{}}, nil
		}
		a := n.answers[0]
		n.answers = n.answers[1:]
		return a, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); managerSide.Close(); nodeSide.Close() })
	go func() { _ = node.Serve(ctx, nodeSide) }()
	go func() { _ = manager.Serve(ctx, managerSide) }()
	m.mu.Lock()
	m.peer = manager
	m.info = proto.NodeInfo{Protocol: 1, Capabilities: capabilities, Version: "v1.0.0"}
	m.mu.Unlock()
}

func (n *spanNode) askedNow() (int, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.asked, n.traced
}

// A round asks each of the manager's own computers whose node announces telemetry_relay, again at once after a full
// answer and five times at most, without a trace; never one reached through a member hub or one that does not
// announce it. What it takes goes on to telemetry, and the computer's tally says what became of the rest.
func TestPullNodeSpans(t *testing.T) {
	tracesOn(t)
	d := New(Options{})
	now := time.Now()
	full := make([]proto.RelaySpan, proto.RelaySpansMost)
	for i := range full {
		full[i] = spanOf(spansTrace, fmt.Sprintf("%016x", i+1), now)
	}
	last := []proto.RelaySpan{spanOf(spansTrace, "b7ad6b7169203331", now), spanOf(otherTrace, "b7ad6b7169203332", now)}
	boxNode := &spanNode{answers: []proto.RelaySpans{{Spans: full}, {Spans: last, Dropped: 5}}}
	box := newMachine(d, MachineConfig{ID: "box", Name: "box", Kind: "ssh"})
	d.addEntry(box)
	boxNode.connect(t, box, nodeproto.TelemetryRelay)
	d.handedTrace("box", spansHandedT)

	busyNode := &spanNode{}
	for range nodeSpansCalls + 2 {
		busyNode.answers = append(busyNode.answers, proto.RelaySpans{Spans: full})
	}
	busy := newMachine(d, MachineConfig{ID: "busy", Name: "busy", Kind: "ssh"})
	d.addEntry(busy)
	busyNode.connect(t, busy, nodeproto.TelemetryRelay)

	memberNode, oldNode := &spanNode{}, &spanNode{}
	member := newMachine(d, MachineConfig{ID: "member", Name: "member", Kind: "ssh"})
	member.derived = true
	d.addEntry(member)
	memberNode.connect(t, member, nodeproto.TelemetryRelay)
	old := newMachine(d, MachineConfig{ID: "old", Name: "old", Kind: "ssh"})
	d.addEntry(old)
	oldNode.connect(t, old)

	d.pullNodeSpans(t.Context())

	if asked, traced := boxNode.askedNow(); asked != 2 || traced != 0 {
		t.Errorf("box asked %d times (%d with a trace), want 2 without", asked, traced)
	}
	if asked, _ := busyNode.askedNow(); asked != nodeSpansCalls {
		t.Errorf("a node with more than a round's worth asked %d times, want %d", asked, nodeSpansCalls)
	}
	if asked, _ := memberNode.askedNow(); asked != 0 {
		t.Error("a member hub's computer asked")
	}
	if asked, _ := oldNode.askedNow(); asked != 0 {
		t.Error("a node without telemetry_relay asked")
	}
	d.nodeSpans.mu.Lock()
	defer d.nodeSpans.mu.Unlock()
	got := *d.nodeSpans.told["box"]
	got.since = time.Time{}
	if want := (nodeSpansTally{exported: proto.RelaySpansMost + 1, unhanded: 1, onNode: 5}); got != want {
		t.Errorf("box's tally %+v, want %+v", got, want)
	}
	if got := d.nodeSpans.told["busy"]; got == nil || got.unhanded != nodeSpansCalls*proto.RelaySpansMost || got.exported != 0 {
		t.Errorf("busy's tally %+v: its spans continue no trace handed to it", got)
	}
}

// A pull is ok with spans, empty without, refused when the node answers with an error and error when it does not
// answer at all (persona.relay.outcome).
func TestPullOutcome(t *testing.T) {
	for _, tc := range []struct {
		spans int
		err   error
		want  string
	}{
		{3, nil, "ok"},
		{0, nil, "empty"},
		{0, &rpc.Error{Code: "forbidden", Message: "no"}, "refused"},
		{0, fmt.Errorf("telemetry.spans: %w", &rpc.Error{Code: "unknown_method"}), "refused"},
		{0, context.DeadlineExceeded, "error"},
		{0, rpc.ErrClosed, "error"},
		{0, rpc.NotSent(errors.New("gone")), "error"},
	} {
		if got := pullOutcome(tc.spans, tc.err); got != tc.want {
			t.Errorf("pullOutcome(%d, %v) = %q, want %q", tc.spans, tc.err, got, tc.want)
		}
	}
}

// A computer's failed pulls are told at once the first time, then at most every nodeSpansLogEvery with how many
// failed since; another computer's are its own.
func TestPullFailedTellsAtMostEveryTenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	var r nodeSpanRelay
	if n, say := r.pullFailed("box", now); !say || n != 1 {
		t.Errorf("first failure: %d, %t; want it told at once", n, say)
	}
	for _, at := range []time.Duration{time.Second, 9 * time.Minute} {
		if _, say := r.pullFailed("box", now.Add(at)); say {
			t.Errorf("told again %s after", at)
		}
	}
	if n, say := r.pullFailed("mini", now.Add(time.Minute)); !say || n != 1 {
		t.Errorf("another computer's first failure: %d, %t", n, say)
	}
	if n, say := r.pullFailed("box", now.Add(nodeSpansLogEvery)); !say || n != 3 {
		t.Errorf("after ten minutes: %d, %t; want the 3 failed since told", n, say)
	}
}

// A node that refuses the pull is told in the log as a WARN line (no error report of its own), once in ten minutes
// however many rounds fail; a node answering with nothing is not told.
func TestPullNodeSpansTellsFailures(t *testing.T) {
	tracesOn(t)
	var mu sync.Mutex
	var lines []string
	d := New(Options{Logf: func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	}})
	refusing := &spanNode{refuse: true}
	box := newMachine(d, MachineConfig{ID: "box", Name: "box", Kind: "ssh"})
	d.addEntry(box)
	refusing.connect(t, box, nodeproto.TelemetryRelay)
	quiet := newMachine(d, MachineConfig{ID: "quiet", Name: "quiet", Kind: "ssh"})
	d.addEntry(quiet)
	(&spanNode{}).connect(t, quiet, nodeproto.TelemetryRelay)

	d.pullNodeSpans(t.Context())
	d.pullNodeSpans(t.Context())

	if asked, _ := refusing.askedNow(); asked != 2 {
		t.Errorf("the refusing node asked %d times, want once a round", asked)
	}
	mu.Lock()
	defer mu.Unlock()
	var told []string
	for _, l := range lines {
		if strings.Contains(l, "node spans: the pull") {
			told = append(told, l)
		}
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "WARN [box] node spans: the pull got refused: ") || !strings.HasSuffix(told[0], "(1 failed since this was last said)") {
		t.Fatalf("failure lines %q; want one WARN line for box", told)
	}
	// as the manager writes it (assistant/main.go: "devices: " and a time stamp), it is no error line
	if line := "devices: 2026/12/19 08:00:00 " + told[0]; errreport.IsErrorLine(line) {
		t.Errorf("%q would be reported as an error", line)
	}
}

// The hub may not ask a node for its spans (the manager exports them), and the trace a hub's call carries is noted
// as handed to that computer while traces are sent.
func TestNodeSpansHubCalls(t *testing.T) {
	tracesOn(t)
	d := newTestDevices(t)
	n := &testNode{}
	connectedMachine(t, d, "box", n)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hubSide, managerSide := net.Pipe()
	defer hubSide.Close()
	defer managerSide.Close()
	hub, manager := rpc.New("h", hubSide), rpc.New("s", managerSide)
	manager.AcceptTrace = true
	manager.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		out, _, err := d.Request(ctx, method, params)
		return out, err
	}
	go func() { _ = hub.Serve(ctx, hubSide) }()
	go func() { _ = manager.Serve(ctx, managerSide) }()

	var out json.RawMessage
	err := hub.Call(ctx, devicewire.MethodCall, devicewire.NodeCall{MachineID: "box", Method: proto.MethodTelemetrySpans}, &out)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "forbidden" || len(n.seen(proto.MethodTelemetrySpans)) != 0 {
		t.Errorf("the hub asked a node for its spans: %v", err)
	}
	call := devicewire.NodeCall{MachineID: "box", Method: "session.send", TimeoutMS: 2000}
	if err := hub.Call(rpc.WithTrace(ctx, spansHandedT), devicewire.MethodCall, call, &out); err != nil {
		t.Fatal(err)
	}
	d.nodeSpans.mu.Lock()
	defer d.nodeSpans.mu.Unlock()
	if until, ok := d.nodeSpans.traces["box"][spansTrace]; !ok || time.Until(until) < nodeTraceKeep-time.Minute {
		t.Errorf("the hub's trace noted as handed to box until %v (%v)", until, ok)
	}
}
