package models

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// cursorHistoryOf reads node.configure {"cursor_history"} from the calls, false when none carries it.
func cursorHistoryOf(t *testing.T, calls []devicewire.NodeCall) (on, found bool) {
	t.Helper()
	for _, c := range calls {
		if c.Method != "node.configure" {
			continue
		}
		var p struct {
			CursorHistory *bool `json:"cursor_history"`
		}
		if err := json.Unmarshal(c.Params, &p); err != nil {
			t.Fatal(err)
		}
		if p.CursorHistory != nil {
			return *p.CursorHistory, true
		}
	}
	return false, false
}

// Core cursor-agent detected on a computer turns on its Cursor CLI history automatically (unless hidden in
// launchers.hidden). Computers without core cursor-agent stay off unless an external Cursor wrapper is opted in under
// Settings › discovered tools, and opt-in changes are pushed to an online node at once.
func TestCursorHistoryFollowsCoreAndExternalOptIn(t *testing.T) {
	s, f := discoveredTestService(t)
	ctx := context.Background()

	// box-a has built-in core cursor -> cursor_history is on automatically without opt-in.
	if on, found := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-a")); !found || !on {
		t.Fatalf("box-a: core cursor should turn cursor_history on automatically (found %v, on %v)", found, on)
	}
	// box-b has no cursor launcher -> cursor_history stays off.
	if on, found := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-b")); !found || on {
		t.Fatalf("box-b: without cursor, cursor_history should be false (found %v, on %v)", found, on)
	}

	// Add an external Cursor wrapper on box-b; it stays off until explicitly opted in.
	f.zshrc["box-b"] = append(f.zshrc["box-b"], proto.Launcher{
		Name: "cursor-custom", Agent: "cursor", Source: "zshrc", BaseURL: "https://gw.example.com",
	})
	if err := s.host.Store().PutSetting(ctx, LaunchersZshrcKey, f.zshrc); err != nil {
		t.Fatal(err)
	}
	if on, found := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-b")); !found || on {
		t.Fatalf("box-b: un-opted-in external cursor wrapper should keep cursor_history false (found %v, on %v)", found, on)
	}

	devs := &cursorDevs{machines: []devices.Summary{{ID: "box-a", Online: true}, {ID: "box-b", Online: true}}}
	f.devs = devs

	rec := request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-b","source":"zshrc","launcher":"cursor-custom","enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT enable cursor-custom: %d %s", rec.Code, rec.Body.String())
	}
	if on, _ := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-b")); !on {
		t.Fatal("box-b: on once external cursor wrapper is switched on")
	}
	devs.waitFor(t, "box-b", "true")
	if got := devs.last("box-a"); got != "" {
		t.Fatalf("only the computer whose opt-in changed is told: box-a got %q", got)
	}

	rec = request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-b","source":"zshrc","launcher":"cursor-custom","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable cursor-custom: %d %s", rec.Code, rec.Body.String())
	}
	if on, _ := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-b")); on {
		t.Fatal("box-b: off again once external cursor wrapper is switched off")
	}
	devs.waitFor(t, "box-b", "false")

	// Hiding cursor in launchers.hidden turns off cursor_history for box-a too.
	if err := s.host.Store().PutSetting(ctx, LaunchersHiddenKey, []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	if on, _ := cursorHistoryOf(t, s.NodeConnectCalls(ctx, "box-a")); on {
		t.Fatal("box-a: hidden cursor should turn cursor_history off")
	}
}

// cursorDevs is a fleet whose nodes take node.configure and remember the cursor_history each was told.
type cursorDevs struct {
	DeviceLayer
	machines []devices.Summary
	mu       sync.Mutex
	told     map[string][]string
}

func (d *cursorDevs) List() []devices.Summary    { return d.machines }
func (d *cursorDevs) Has(id string) bool         { return true }
func (d *cursorDevs) Canonical(id string) string { return id }

func (d *cursorDevs) CallNode(_ context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	if method != "node.configure" {
		return json.RawMessage(`{}`), nil
	}
	var p struct {
		CursorHistory *bool `json:"cursor_history"`
	}
	_ = json.Unmarshal(params, &p)
	if p.CursorHistory != nil {
		d.mu.Lock()
		if d.told == nil {
			d.told = map[string][]string{}
		}
		d.told[id] = append(d.told[id], strconv.FormatBool(*p.CursorHistory))
		d.mu.Unlock()
	}
	return json.RawMessage(`{}`), nil
}

// last is the last cursor_history the computer was told, "" for none.
func (d *cursorDevs) last(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if l := d.told[id]; len(l) > 0 {
		return l[len(l)-1]
	}
	return ""
}

func (d *cursorDevs) waitFor(t *testing.T, machine, want string) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for d.last(machine) != want {
		select {
		case <-deadline.C:
			t.Fatalf("cursor history on %s = %s, want %s", machine, d.last(machine), want)
		case <-tick.C:
		}
	}
}
