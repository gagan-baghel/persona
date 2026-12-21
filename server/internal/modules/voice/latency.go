package voice

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// A call's latency and route outcomes (#38006, #33179 "Measurement"; docs/assistant/voice.md "Latency and routes"):
// how long the user waited, measured inside this extension, and whether the routes the model chose worked. The call's
// last log line says its own figures and GET /info those of the calls ended since the extension started.
//
// Only times and counts are kept: never audio, what was said or typed, a reply, a task, a tool's arguments or result,
// nor an id. Every interval starts and stops at a frame this extension handles, so it excludes the device's capture
// and playout, the network to the app and human perception; it includes the upstream service, the hub and the
// extension's own scheduling.

// latencyMetric is one of the intervals measured.
type latencyMetric int

const (
	// pauseToAudio: the last voiced microphone frame heard while no model speech played, to the first reply audio
	// frame queued for the app after it.
	pauseToAudio latencyMetric = iota
	// bargeToClear: the first voiced microphone frame of a stretch heard over the model's playing speech, to the
	// clear frame queued for the app (whoever decided it: the energy rule, the service's own interruption or the
	// app's interrupt frame).
	bargeToClear
	// toolTrip: a hub tool's function call read from the upstream, to its result going back on that call
	// (handovers, controls and remain_silent excluded).
	toolTrip
	// firstUseful: the user's last pause before the model chose a route, to the first useful result of it handed
	// to the model: a hub tool's result without a failure code, or the first agent answer of a handover's run.
	// One sample per pause.
	firstUseful
	latencyMetrics
)

// latencyNames are the metrics' names in GET /info, latencyLogNames in the log, latencyBounds what each measures.
var (
	latencyNames    = [latencyMetrics]string{"pause_to_first_audio", "barge_in_to_clear", "tool_round_trip", "first_useful_result"}
	latencyLogNames = [latencyMetrics]string{"pause to first audio", "barge-in to clear", "tool round trip", "first useful result"}
	latencyBounds   = [latencyMetrics]string{
		"last voiced microphone frame heard while no model speech played → first reply audio frame queued for the app",
		"first voiced microphone frame over the model's playing speech → clear frame queued for the app",
		"hub tool function call read from the upstream → its result sent back on the call",
		"user's last pause before the route → first tool result without a failure code or first agent answer of the run",
	}
)

const (
	// pauseAudioMost: a first reply audio later than this after the pause did not answer it (a run's result said
	// later, a nudge): no sample.
	pauseAudioMost = 30 * time.Second
	// usefulMost: a result later than this is not counted as the pause's first useful one.
	usefulMost = 10 * time.Minute
	// latencyKept: the most recent samples of each metric GET /info aggregates.
	latencyKept = 512
	// latencyCallKept: the most samples of each metric one call keeps for its log line.
	latencyCallKept = 256
)

// routeCounts are the routes the model chose: hub tools (and how many answered without a failure code), function
// calls of tools the session did not declare, and handover runs (and how many did not end refused, failed or
// unknown). A proxy: the extension never reads what was asked, so it cannot judge the intent, only whether the route
// was accepted and produced a result.
type routeCounts struct {
	tools, toolsOK, undeclared, handovers, handoversOK int
}

func (r routeCounts) total() int { return r.tools + r.undeclared + r.handovers }
func (r routeCounts) ok() int    { return r.toolsOK + r.handoversOK }

func (r *routeCounts) add(o routeCounts) {
	r.tools += o.tools
	r.toolsOK += o.toolsOK
	r.undeclared += o.undeclared
	r.handovers += o.handovers
	r.handoversOK += o.handoversOK
}

// handoverOK: a handover run's last state is one that reached the hub and was not refused or lost.
func handoverOK(state string) bool {
	return !slices.Contains([]string{runRefused, runFailed, runUnknown}, state)
}

// callTimes is one call's clocks and samples (its own lock, taken last: nothing else is taken while it is held).
type callTimes struct {
	mu      sync.Mutex
	samples [latencyMetrics][]time.Duration
	routes  routeCounts

	pause      time.Time // the last voiced frame heard while no model speech played
	awaitAudio bool      // pause has not had its first reply audio yet
	onset      time.Time // the first voiced frame of the stretch over the model's speech (zero: none)
	over       time.Time // the stretch's last voiced frame
	usefulFrom time.Time // the pause the last first-useful sample was measured from
}

func (t *callTimes) add(m latencyMetric, d time.Duration) {
	if d < 0 {
		return
	}
	if len(t.samples[m]) >= latencyCallKept {
		t.samples[m] = t.samples[m][1:]
	}
	t.samples[m] = append(t.samples[m], d)
}

// heard takes a microphone frame the app sent at now: voiced or not, and whether the model's speech was playing.
func (t *callTimes) heard(now time.Time, voiced, playing bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case voiced && !playing:
		t.pause, t.awaitAudio = now, true
	case voiced:
		if t.onset.IsZero() {
			t.onset = now
		}
		t.over = now
	case !t.onset.IsZero() && now.Sub(t.over) > bargeGap:
		t.onset = time.Time{} // the stretch ended without a clear
	}
}

// audioOut takes a reply audio frame queued for the app at now.
func (t *callTimes) audioOut(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.awaitAudio {
		return
	}
	t.awaitAudio = false
	if d := now.Sub(t.pause); d <= pauseAudioMost {
		t.add(pauseToAudio, d)
	}
}

// cleared takes a clear frame queued for the app at now.
func (t *callTimes) cleared(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.onset.IsZero() {
		return // nobody talked over the speech: the model's own silence, a remain_silent
	}
	if now.Sub(t.over) <= bargeConfirm {
		t.add(bargeToClear, now.Sub(t.onset))
	}
	t.onset = time.Time{}
}

// lastPause is the user's last pause, what a route the model chooses now is measured from (zero: none yet).
func (t *callTimes) lastPause() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pause
}

// toolAnswered takes a hub tool's result: called at called, answered at now, with its failure code ("" none), for
// the route chosen after the pause from.
func (t *callTimes) toolAnswered(from, called, now time.Time, code string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.add(toolTrip, now.Sub(called))
	t.routes.tools++
	if code == "" {
		t.routes.toolsOK++
		t.usefulLocked(from, now)
	}
}

// undeclared takes a function call of a tool the session did not declare.
func (t *callTimes) undeclared() {
	t.mu.Lock()
	t.routes.undeclared++
	t.mu.Unlock()
}

// useful takes the first agent answer of a handover's run, chosen after the pause from, handed to the model at now.
func (t *callTimes) useful(from, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.usefulLocked(from, now)
}

func (t *callTimes) usefulLocked(from, now time.Time) {
	if from.IsZero() || !from.After(t.usefulFrom) || now.Sub(from) > usefulMost {
		return // no pause, or that pause (or a later one) had its first useful result already
	}
	t.usefulFrom = from
	t.add(firstUseful, now.Sub(from))
}

// callFigures are what a call adds to the extension's aggregate as it ends.
type callFigures struct {
	samples [latencyMetrics][]time.Duration
	routes  routeCounts
}

// figures are the call's samples, with its handover runs by their last states.
func (t *callTimes) figures(runStates map[string]string) callFigures {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := callFigures{routes: t.routes}
	for m := range latencyMetrics {
		f.samples[m] = slices.Clone(t.samples[m])
	}
	for _, s := range runStates {
		f.routes.handovers++
		if handoverOK(s) {
			f.routes.handoversOK++
		}
	}
	return f
}

// percentiles are the nearest-rank p50 and p95 of samples (nonempty), which it sorts.
func percentiles(samples []time.Duration) (p50, p95 time.Duration) {
	slices.Sort(samples)
	n := len(samples)
	return samples[(50*n-1)/100], samples[(95*n-1)/100]
}

// logLine is the call's figures for its last log line.
func (f callFigures) logLine() string {
	var parts []string
	for m := range latencyMetrics {
		s := slices.Clone(f.samples[m])
		if len(s) == 0 {
			parts = append(parts, latencyLogNames[m]+" none")
			continue
		}
		p50, p95 := percentiles(s)
		parts = append(parts, fmt.Sprintf("%s p50 %v p95 %v (n %d)", latencyLogNames[m], logDur(p50), logDur(p95), len(s)))
	}
	r := f.routes
	rate := "-"
	if r.total() > 0 {
		rate = fmt.Sprintf("%d%%", r.ok()*100/r.total())
	}
	return fmt.Sprintf("latency: %s; routes %d ok %d (%s): tools %d (ok %d), undeclared %d, handovers %d (ok %d)",
		strings.Join(parts, ", "), r.total(), r.ok(), rate, r.tools, r.toolsOK, r.undeclared, r.handovers, r.handoversOK)
}

// latencyBook is the extension's aggregate of the calls ended since it started, for GET /info: the most recent
// latencyKept samples of each metric and the route counts of every call.
type latencyBook struct {
	mu      sync.Mutex
	calls   int
	samples [latencyMetrics][]time.Duration
	routes  routeCounts
}

// add takes an ended call's figures.
func (b *latencyBook) add(f callFigures) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	b.routes.add(f.routes)
	for m := range latencyMetrics {
		b.samples[m] = append(b.samples[m], f.samples[m]...)
		if over := len(b.samples[m]) - latencyKept; over > 0 {
			b.samples[m] = slices.Delete(b.samples[m], 0, over)
		}
	}
}

// latencyWire is one metric in GET /info.
type latencyWire struct {
	Samples  int      `json:"samples"`
	P50Ms    *float64 `json:"p50_ms,omitempty"` // absent with no samples
	P95Ms    *float64 `json:"p95_ms,omitempty"`
	Boundary string   `json:"boundary"`
}

// routesWire is the route outcomes in GET /info.
type routesWire struct {
	Routes      int      `json:"routes"`
	OK          int      `json:"ok"`
	OKRate      *float64 `json:"ok_rate,omitempty"` // ok / routes; absent with no routes
	Tools       int      `json:"tools"`
	ToolsOK     int      `json:"tools_ok"`
	Undeclared  int      `json:"undeclared"`
	Handovers   int      `json:"handovers"`
	HandoversOK int      `json:"handovers_ok"`
	Boundary    string   `json:"boundary"`
	FirstUseful string   `json:"first_useful_result"` // its latency is under metrics
}

// statsWire is GET /info's stats.
type statsWire struct {
	Scope   string                 `json:"scope"`
	Calls   int                    `json:"calls"`
	Latency map[string]latencyWire `json:"latency"`
	Routing routesWire             `json:"routing"`
}

const (
	statsScope = "calls ended since the extension started; the most recent 512 samples of each interval; " +
		"times inside the extension only (no device capture or playout, network to the app or perception); " +
		"no audio, words, tool arguments or ids"
	routesBoundary = "proxy, no content read: a hub tool answered without a failure code, or a handover run that did " +
		"not end refused, failed or unknown; undeclared tool calls count as not ok"
)

// wire is the aggregate for GET /info.
func (b *latencyBook) wire() statsWire {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := statsWire{Scope: statsScope, Calls: b.calls, Latency: map[string]latencyWire{}}
	for m := range latencyMetrics {
		w := latencyWire{Samples: len(b.samples[m]), Boundary: latencyBounds[m]}
		if w.Samples > 0 {
			p50, p95 := percentiles(slices.Clone(b.samples[m]))
			p50ms, p95ms := ms(p50), ms(p95)
			w.P50Ms, w.P95Ms = &p50ms, &p95ms
		}
		out.Latency[latencyNames[m]] = w
	}
	r := b.routes
	out.Routing = routesWire{Routes: r.total(), OK: r.ok(), Tools: r.tools, ToolsOK: r.toolsOK, Undeclared: r.undeclared,
		Handovers: r.handovers, HandoversOK: r.handoversOK, Boundary: routesBoundary, FirstUseful: "latency." + latencyNames[firstUseful]}
	if r.total() > 0 {
		rate := float64(r.ok()) / float64(r.total())
		out.Routing.OKRate = &rate
	}
	return out
}

// ms is d in milliseconds, to the microsecond.
func ms(d time.Duration) float64 {
	return float64(d.Round(time.Microsecond)) / float64(time.Millisecond)
}
