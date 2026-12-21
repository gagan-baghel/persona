package voice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLatencyPercentilesNearestRank(t *testing.T) {
	var samples []time.Duration
	for i := 100; i > 0; i-- {
		samples = append(samples, time.Duration(i)*time.Millisecond)
	}
	if p50, p95 := percentiles(samples); p50 != 50*time.Millisecond || p95 != 95*time.Millisecond {
		t.Fatalf("p50 %v p95 %v", p50, p95)
	}
	if p50, p95 := percentiles([]time.Duration{7 * time.Millisecond}); p50 != 7*time.Millisecond || p95 != p50 {
		t.Fatalf("one sample: p50 %v p95 %v", p50, p95)
	}
	if p50, p95 := percentiles([]time.Duration{3, 1, 2}); p50 != 2 || p95 != 3 {
		t.Fatalf("three samples: p50 %v p95 %v", p50, p95)
	}
}

// A synthetic clock drives each interval's start and stop rules.
func TestCallTimesIntervals(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	var c callTimes

	// The user talks, pauses; the reply's first audio is the sample, later frames are not.
	c.heard(at(0), true, false)
	c.heard(at(20), true, false)
	c.heard(at(40), false, false)
	c.audioOut(at(820))
	c.audioOut(at(840))
	// Echo of the model's speech, or a cough over it, never starts a pause.
	c.heard(at(900), true, true)
	c.heard(at(1300), false, true) // past bargeGap: that stretch ended without a clear
	c.audioOut(at(1400))
	// A barge-in: its stretch starts at its first voiced frame over the speech.
	c.heard(at(2000), true, true)
	c.heard(at(2020), true, true)
	c.cleared(at(2350))
	// A clear nobody talked over (remain_silent) is no sample.
	c.cleared(at(2400))
	// A reply long after the pause did not answer it.
	c.heard(at(3000), true, false)
	c.audioOut(at(3000).Add(pauseAudioMost + time.Second))

	f := c.figures(nil)
	if got := f.samples[pauseToAudio]; !slices.Equal(got, []time.Duration{800 * time.Millisecond}) {
		t.Errorf("pause to first audio: %v", got)
	}
	if got := f.samples[bargeToClear]; !slices.Equal(got, []time.Duration{350 * time.Millisecond}) {
		t.Errorf("barge-in to clear: %v", got)
	}
}

func TestCallTimesRoutes(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	var c callTimes
	c.heard(at(0), true, false)
	from := c.lastPause()
	c.toolAnswered(from, at(500), at(700), "failed") // no useful result: a failure code
	c.toolAnswered(from, at(800), at(900), "")       // the pause's first useful result
	c.toolAnswered(from, at(950), at(1000), "")      // the same pause's second: no sample
	c.undeclared()
	c.useful(from, at(5000)) // a handover's answer to the same pause: not its first
	c.heard(at(6000), true, false)
	c.useful(c.lastPause(), at(9000))
	c.useful(time.Time{}, at(9500)) // a route without a pause before it (typed only)

	f := c.figures(map[string]string{"r1": runDone, "r2": runRefused, "r3": runWorking, "r4": runFailed})
	if got := f.samples[toolTrip]; !slices.Equal(got, []time.Duration{200 * time.Millisecond, 100 * time.Millisecond, 50 * time.Millisecond}) {
		t.Errorf("tool round trip: %v", got)
	}
	if got := f.samples[firstUseful]; !slices.Equal(got, []time.Duration{900 * time.Millisecond, 3 * time.Second}) {
		t.Errorf("first useful result: %v", got)
	}
	want := routeCounts{tools: 3, toolsOK: 2, undeclared: 1, handovers: 4, handoversOK: 2}
	if f.routes != want {
		t.Errorf("routes %+v, want %+v", f.routes, want)
	}
	line := f.logLine()
	for _, s := range []string{"pause to first audio none", "tool round trip p50 100ms p95 200ms (n 3)",
		"first useful result p50 900ms p95 3s (n 2)", "routes 8 ok 4 (50%): tools 3 (ok 2), undeclared 1, handovers 4 (ok 2)"} {
		if !strings.Contains(line, s) {
			t.Errorf("log line lacks %q: %s", s, line)
		}
	}
}

func TestLatencyBookKeepsRecentSamples(t *testing.T) {
	var b latencyBook
	if w := b.wire(); w.Calls != 0 || w.Latency["pause_to_first_audio"].P50Ms != nil || w.Routing.OKRate != nil {
		t.Fatalf("empty book: %+v", w)
	}
	for i := range latencyKept + 10 {
		var f callFigures
		f.samples[toolTrip] = []time.Duration{time.Duration(i+1) * time.Millisecond}
		f.routes = routeCounts{tools: 1, toolsOK: i % 2}
		b.add(f)
	}
	w := b.wire()
	tool := w.Latency["tool_round_trip"]
	if w.Calls != latencyKept+10 || tool.Samples != latencyKept || *tool.P50Ms != 266 || *tool.P95Ms != 497 {
		t.Fatalf("book: calls %d, tool %+v p50 %v p95 %v", w.Calls, tool, *tool.P50Ms, *tool.P95Ms)
	}
	if w.Routing.Routes != latencyKept+10 || w.Routing.OK != (latencyKept+10)/2 || *w.Routing.OKRate != 0.5 {
		t.Fatalf("routing %+v", w.Routing)
	}
	for _, name := range latencyNames {
		if w.Latency[name].Boundary == "" {
			t.Errorf("%s states no boundary", name)
		}
	}
}

// The offline synthetic call fixture: a scripted provider, a loopback hub and unpaced synthetic microphone frames take
// one call through every measured interval and route (a pause answered with audio, a barge-in the energy rule clears,
// a hub tool, a tool the session did not declare, and a handover answered by the main conversation). The call's last
// log line and GET /info carry the counts and percentiles, and none of the call's words, arguments or ids.
func TestLatencyStatsOnSyntheticCall(t *testing.T) {
	const (
		typed  = "zebra-typed-41 go ahead"
		task   = "quokka-task-77 fix the login tests"
		answer = "narwhal-answer-29 the tests pass now"
		query  = "ocelot-query-13"
	)
	setVar(t, &gateWait, 300*time.Millisecond)
	paused := make(chan *websocket.Conn, 4)
	silence := b64(tone(320, 0))
	up := newFakeUpstream(t, func(u *fakeUpstream, ws *websocket.Conn, f map[string]any) {
		switch f["type"] {
		case "session.start":
			u.send(ws, map[string]any{"type": "session.started", "session": map[string]any{}})
		case "session.input_audio.append":
			if f["audio"] == silence {
				select {
				case paused <- ws:
				default:
				}
			}
		}
	})
	hub := agentHub(t)
	hub.reply = func(string) string { return answer }
	pl := testPlugin(t, Config{Providers: []Provider{{ID: "rt", URL: up.url(), Models: []string{"m1"}, Tools: new(true)}}}, hub.server(t))
	logs := captureLog(t, pl)
	a := dialApp(t, pl, boundStart("a1", map[string]any{"echo_cancellation": true}))
	a.until(ofType("ready"))

	// The user asks; the model looks something up, calls a tool it was not given, and answers aloud.
	a.speak(200*time.Millisecond, true)
	a.speak(20*time.Millisecond, false)
	var ws *websocket.Conn
	select {
	case ws = <-paused:
	case <-time.After(3 * time.Second):
		t.Fatal("no pause reached the provider")
	}
	up.send(ws, map[string]any{"type": "session.delegation.created", "delegation": map[string]any{"id": "d1", "target": "client"}})
	up.send(ws, map[string]any{"type": "response.event", "delegation_id": "d1", "event": map[string]any{
		"type": "function_call", "call_id": "tool1", "name": "list_agents", "arguments": "{}",
	}})
	if f := up.next("session.commentary.append"); f["delegation_id"] != "d1" {
		t.Fatalf("tool result: %v", f)
	}
	up.send(ws, map[string]any{"type": "response.event", "event": map[string]any{
		"type": "function_call", "call_id": "tool2", "name": "not_declared", "arguments": fmt.Sprintf(`{"query":%q}`, query),
	}})
	logs.wait("call 1: call tool2: not_declared is a tool this session did not declare: ignored")
	for range 10 { // 2 s at 24 kHz, in frames under the socket's read limit
		up.send(ws, map[string]any{"type": "session.output_audio.delta", "delta": b64(tone(4800, 500))})
	}
	select {
	case <-a.audio:
	case <-time.After(3 * time.Second):
		t.Fatal("no reply audio")
	}

	// The user talks over the speech: the energy rule clears it.
	a.speak(400*time.Millisecond, true)
	a.until(ofType("clear"))

	// The user asks for work and confirms it by typing; the main conversation answers.
	a.speak(200*time.Millisecond, true)
	a.speak(20*time.Millisecond, false)
	a.send(map[string]any{"type": "text", "text": typed})
	a.until(finalLine("user", typed))
	delegate(up, ws, "d2", task)
	up.send(ws, map[string]any{"type": "response.event", "delegation_id": "d2", "event": map[string]any{
		"type": "function_call", "call_id": "c2", "name": "delegate_task", "arguments": fmt.Sprintf(`{"task":%q}`, task),
	}})
	m := hub.waitSent(1)
	a.runStates(m.ID, runDone)
	if got := content(up.nextMatch(on("d2"))); !strings.Contains(got, answer) {
		t.Fatalf("result: %s", got)
	}
	_ = a.c.Close(websocket.StatusNormalClosure, "bye")
	end := logs.wait("call 1: conversation closed")

	for _, want := range []string{"pause to first audio p50 ", "barge-in to clear p50 ", "tool round trip p50 ",
		"routes 3 ok 2 (66%): tools 1 (ok 1), undeclared 1, handovers 1 (ok 1)"} {
		if !strings.Contains(end, want) {
			t.Errorf("the call's last line lacks %q: %s", want, end)
		}
	}
	for _, want := range []string{"pause to first audio", "barge-in to clear", "tool round trip"} {
		if !strings.Contains(end, want+" p50 ") || !strings.Contains(end[strings.Index(end, want):], "(n 1)") {
			t.Errorf("%s: not one sample: %s", want, end)
		}
	}
	if !strings.Contains(end, "first useful result p50 ") || !strings.Contains(end, "(n 2)") {
		t.Errorf("first useful result: not two samples: %s", end)
	}

	srv := pl.Handler()
	req, _ := http.NewRequest(http.MethodGet, "/info", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	body := rec.Body.String()
	var info struct {
		Stats statsWire `json:"stats"`
	}
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		t.Fatal(err)
	}
	s := info.Stats
	samples := map[string]int{"pause_to_first_audio": 1, "barge_in_to_clear": 1, "tool_round_trip": 1, "first_useful_result": 2}
	for name, n := range samples {
		if got := s.Latency[name]; got.Samples != n || got.P50Ms == nil || got.P95Ms == nil || got.Boundary == "" {
			t.Errorf("/info %s: %+v", name, got)
		}
	}
	if s.Calls != 1 || s.Routing.Routes != 3 || s.Routing.OK != 2 || s.Routing.Undeclared != 1 || s.Scope == "" {
		t.Errorf("/info stats: %+v", s)
	}
	all := logs.String() + body
	for _, words := range []string{"zebra-typed", "quokka-task", "narwhal-answer", "ocelot-query", "修登录页", "web-api"} {
		if strings.Contains(logs.String()+body, words) {
			t.Errorf("content %q leaked:\n%s", words, all)
		}
	}
	if strings.Contains(body, "d1") || strings.Contains(body, "tool1") || strings.Contains(body, m.ID) {
		t.Errorf("/info has an id: %s", body)
	}
}
