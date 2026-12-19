package devices

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// liveRepliesCalls lists what each node.configure said about live replies, and whether that call also carried the
// config directories (a call without them would make the node forget the ones it has).
func liveRepliesCalls(seen []map[string]any) (said []bool, withDirs []bool) {
	for _, c := range seen {
		if c["method"] != "node.configure" {
			continue
		}
		if v, ok := c["claude_live_replies"].(bool); ok {
			said = append(said, v)
			_, dirs := c["claude_dirs"]
			withDirs = append(withDirs, dirs)
		}
	}
	return said, withDirs
}

// Never set (a hub upgraded without anyone touching the switch), live replies are on.
func TestLiveRepliesDefaultOn(t *testing.T) {
	h := newTestDevices(t)
	m, _ := herdrMac(t, h, "mac", false)
	mux := h.Handler(http.NotFoundHandler())
	if code, out := call(t, mux, "GET", "/api/v1/machines/mac/claude-live-replies", ""); code != 200 || out["on"] != true {
		t.Fatalf("default: %d %v", code, out)
	}
	if !m.liveReplies(context.Background()) {
		t.Fatal("configureNode would send off")
	}
}

// The switch is per machine, kept in the hub's settings table (Postgres on a real hub), told to the node at once,
// and the next connection's node.configure carries it.
func TestLiveRepliesSwitch(t *testing.T) {
	h := newTestDevices(t)
	m, seen := herdrMac(t, h, "mac", false)
	other, _ := herdrMac(t, h, "box", false)
	mux := h.Handler(http.NotFoundHandler())

	if code, _ := call(t, mux, "PUT", "/api/v1/machines/mac/claude-live-replies", `{}`); code != 400 {
		t.Fatalf("a body without on: %d", code)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/machines/mac/claude-live-replies", `{"on": false}`); code != 200 || out["on"] != false {
		t.Fatalf("turned off: %d %v", code, out)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		said, withDirs := liveRepliesCalls(seen())
		if len(said) > 0 && !said[len(said)-1] {
			if !withDirs[len(withDirs)-1] {
				t.Fatalf("node.configure without claude_dirs: %v", seen())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node was not told: %v", said)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var stored bool
	if ok, err := h.opts.Store.Setting(context.Background(), liveRepliesKey("mac"), &stored); !ok || err != nil || stored {
		t.Fatalf("kept in settings: ok=%v err=%v value=%v", ok, err, stored)
	}
	if code, out := call(t, mux, "GET", "/api/v1/machines/mac/claude-live-replies", ""); code != 200 || out["on"] != false {
		t.Fatalf("read back: %d %v", code, out)
	}
	if m.liveReplies(context.Background()) || !other.liveReplies(context.Background()) {
		t.Fatal("per machine: the other one is still on")
	}
	if code, out := call(t, mux, "PUT", "/api/v1/machines/mac/claude-live-replies", `{"on": true}`); code != 200 || out["on"] != true {
		t.Fatalf("turned on: %d %v", code, out)
	}
	if code, _ := call(t, mux, "GET", "/api/v1/machines/nope/claude-live-replies", ""); code != 404 {
		t.Fatalf("an unknown machine: %d", code)
	}
	for _, want := range []string{"GET /api/v1/machines/{mid}/claude-live-replies", "PUT /api/v1/machines/{mid}/claude-live-replies"} {
		if !slices.Contains(devicewire.Routes, want) {
			t.Errorf("%s is not relayed by the hub", want)
		}
	}
}

// Connecting tells the node whether its Claude starts load the live replies plugin: on unless the user turned it off.
func TestConfigureNodeSaysLiveReplies(t *testing.T) {
	_, _, m, _ := dirsHub(t)
	f := connectDirsNode(t, m)
	ctx := context.Background()
	m.configureNode(ctx, m.peer, nil, true)
	if err := m.d.opts.Store.PutSetting(ctx, liveRepliesKey(m.cfg.ID), false); err != nil {
		t.Fatal(err)
	}
	m.configureNode(ctx, m.peer, nil, true)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.configure) != 2 || string(f.configure[0]["claude_live_replies"]) != "true" || string(f.configure[1]["claude_live_replies"]) != "false" {
		t.Fatalf("claude_live_replies in node.configure: %v", f.configure)
	}
}

// The generalized switch (#26900) names each engine it covers, and leaves the old Claude key and route answering as
// they did: on alone is the Claude choice, engines sets only the ones it names, and an engine this hub does not know is
// refused. Every engine is on until someone turns it off, as the old switch was.
func TestLiveRepliesEngines(t *testing.T) {
	h := newTestDevices(t)
	m, seen := herdrMac(t, h, "mac", false)
	mux := h.Handler(http.NotFoundHandler())

	if code, out := call(t, mux, "GET", "/api/v1/machines/mac/live-replies", ""); code != 200 || out["on"] != true {
		t.Fatalf("default: %d %v", code, out)
	}
	engines, _ := out_engines(t, mux)
	if engines["claude"] != true || engines["agy"] != true {
		t.Fatalf("default engines: %v", engines)
	}
	if code, _ := call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{}`); code != 400 {
		t.Fatalf("a body naming nothing: %d", code)
	}
	if code, _ := call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"engines":{"unknown":false}}`); code != 400 {
		t.Fatalf("an engine the hub does not know: %d", code)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"engines":{"agy":false}}`); code != 200 || out["on"] != true {
		t.Fatalf("turning agy off: %d %v", code, out)
	}
	if m.liveRepliesFor(context.Background(), "claude") != true || m.liveRepliesFor(context.Background(), "agy") != false {
		t.Fatal("engines are not per engine")
	}
	var stored bool
	if ok, err := h.opts.Store.Setting(context.Background(), liveRepliesEngineKey("mac", "agy"), &stored); !ok || err != nil || stored {
		t.Fatalf("agy kept in settings: ok=%v err=%v value=%v", ok, err, stored)
	}
	if ok, _ := h.opts.Store.Setting(context.Background(), liveRepliesKey("mac"), &stored); ok {
		t.Fatalf("agy's choice wrote the Claude key: %v", stored)
	}
	eventually(t, 2*time.Second, "the node told the engines", func() bool {
		last := liveRepliesMapCalls(seen())
		return len(last) > 0 && last[len(last)-1]["agy"] == false && last[len(last)-1]["claude"] == true
	})
	// on alone is the Claude choice, as the old route's body.
	if code, out := call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"on": false}`); code != 200 || out["on"] != false {
		t.Fatalf("on alone: %d %v", code, out)
	}
	if engines, _ := out_engines(t, mux); engines["claude"] != false || engines["agy"] != false {
		t.Fatalf("after on false: %v", engines)
	}
	// The old route still answers and sets only Claude.
	if code, out := call(t, mux, "PUT", "/api/v1/machines/mac/claude-live-replies", `{"on": true}`); code != 200 || out["on"] != true {
		t.Fatalf("old route: %d %v", code, out)
	}
	if engines, _ := out_engines(t, mux); engines["claude"] != true || engines["agy"] != false {
		t.Fatalf("the old route touched agy: %v", engines)
	}
	for _, want := range []string{"GET /api/v1/machines/{mid}/live-replies", "PUT /api/v1/machines/{mid}/live-replies"} {
		if !slices.Contains(devicewire.Routes, want) {
			t.Errorf("%s is not relayed by the hub", want)
		}
	}
}

// out_engines reads GET live-replies' engines map.
func out_engines(t *testing.T, mux http.Handler) (map[string]bool, map[string]any) {
	t.Helper()
	code, out := call(t, mux, "GET", "/api/v1/machines/mac/live-replies", "")
	if code != 200 {
		t.Fatalf("GET live-replies: %d", code)
	}
	raw, _ := out["engines"].(map[string]any)
	engines := map[string]bool{}
	for k, v := range raw {
		on, _ := v.(bool)
		engines[k] = on
	}
	return engines, out
}

// liveRepliesMapCalls is what each node.configure said in live_replies, by engine.
func liveRepliesMapCalls(seen []map[string]any) []map[string]bool {
	var out []map[string]bool
	for _, c := range seen {
		if c["method"] != "node.configure" {
			continue
		}
		raw, ok := c["live_replies"].(map[string]any)
		if !ok {
			continue
		}
		m := map[string]bool{}
		for k, v := range raw {
			on, _ := v.(bool)
			m[k] = on
		}
		out = append(out, m)
	}
	return out
}
