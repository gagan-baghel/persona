package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestManagerStatusUpdatesOnlyItsRosterEntry(t *testing.T) {
	h := newTestHub(t)
	h.bus.idents = newMemManagerStore()
	srv := httptest.NewServer(h.routes())
	t.Cleanup(srv.Close)

	const primary, other = assistantwire.AssistantID, "m-other"
	primaryToken := busToken(t, h, primary, "Primary")
	otherToken := busToken(t, h, other, "Other")
	connect := func(token string, hello busManagerHello) *rawBus {
		t.Helper()
		c := dialRawBus(t, srv, token)
		var reply assistantwire.ManagerStatusHello
		if err := c.call(assistantwire.MethodHello, hello, &reply); err != nil {
			t.Fatal(err)
		}
		if !reply.LiveManagerStatus {
			t.Fatal("manager.hello did not advertise live status updates")
		}
		return c
	}
	baseCaps := []string{assistantwire.CapabilityConfigOwn}
	connect(primaryToken, busManagerHello{ID: primary, Capabilities: baseCaps, Features: []string{"modules", "module.briefing"}})
	otherHello := busManagerHello{ID: other, Capabilities: baseCaps, Features: []string{"modules", "module.voice", "example_feature"}}
	b := connect(otherToken, otherHello)
	old := h.busConnOf(other)

	app := &client{out: make(chan []byte, 32), urlFeatures: map[string]bool{"managers": true}}
	addTestClient(h, app)
	expectPush := func(want bool) {
		t.Helper()
		if want {
			select {
			case raw := <-app.out:
				if string(raw) != `{"type":"managers"}` {
					t.Fatalf("unexpected push: %s", raw)
				}
			default:
				t.Fatal("missing managers invalidation")
			}
		}
		select {
		case raw := <-app.out:
			t.Fatalf("unexpected push: %s", raw)
		default:
		}
	}
	sendStatus := func(raw string, wantPush bool) {
		t.Helper()
		if err := b.peer.Notify(assistantwire.EventManagerStatus, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
		if err := b.call("ping", nil, nil); err != nil { // The Hub handles the event before it reads this request.
			t.Fatal(err)
		}
		expectPush(wantPush)
	}
	checkRoster := func(wantDefault string, features []string, feedTail, pendingRestart bool) {
		t.Helper()
		var roster struct {
			Managers []managerInfo `json:"managers"`
		}
		if code := managersDo(t, h, srv, http.MethodGet, "/api/v1/managers", nil, &roster); code != http.StatusOK {
			t.Fatalf("roster HTTP %d", code)
		}
		for _, m := range roster.Managers {
			if !m.Online || m.Default != (m.ID == wantDefault) {
				t.Errorf("manager %s: online = %t, default = %t, want both managers online and %s default", m.ID, m.Online, m.Default, wantDefault)
			}
			switch m.ID {
			case primary:
				if !slices.Equal(m.ModuleFeatures, []string{"modules", "module.briefing"}) || m.FeedTail || m.PendingRestart {
					t.Errorf("primary's entry changed: %+v", m)
				}
			case other:
				if !slices.Equal(m.ModuleFeatures, features) || m.FeedTail != feedTail || m.PendingRestart != pendingRestart {
					t.Errorf("other's entry = %+v, want features %v, feed_tail %t, pending_restart %t", m, features, feedTail, pendingRestart)
				}
			default:
				t.Errorf("unexpected manager: %+v", m)
			}
		}
		if len(roster.Managers) != 2 {
			t.Fatalf("roster = %+v, want two managers", roster.Managers)
		}
	}
	checkDefaultFeatures := func(id string, has, hasNot []string) {
		t.Helper()
		wantFeatures(t, "client hello for "+id, h.hello().Features, has, hasNot)
		node := newMachine(h, MachineConfig{ID: "computer"})
		config := h.machineConnected(t.Context(), node, time.Now()).Configure
		var features []string
		if err := json.Unmarshal(config["hub_features"], &features); err != nil {
			t.Fatal(err)
		}
		wantFeatures(t, "node configuration for "+id, features, has, hasNot)
	}

	sendStatus(`{"pending_restart":true}`, true) // A legacy Manager sends only its binary restart flag.
	checkRoster(primary, []string{"modules", "module.voice"}, false, true)
	sendStatus(`{"pending_restart":true,"module_features":["modules","module.volc"]}`, true)
	checkRoster(primary, []string{"modules", "module.volc"}, false, true)
	sendStatus(`{"pending_restart":true,"module_features":["module.volc","modules","module.volc","foreign_feature"]}`, false)
	sendStatus(`{"pending_restart":true,"capabilities":["config.own","feed_tail"]}`, true)
	checkRoster(primary, []string{"modules", "module.volc"}, true, true)
	checkDefaultFeatures(primary, []string{"modules", "module.briefing"}, []string{"module.volc", "example_feature"})

	if code := managersDo(t, h, srv, http.MethodPatch, "/api/v1/managers/"+other, map[string]bool{"default": true}, nil); code != http.StatusOK {
		t.Fatalf("switching the default manager: HTTP %d", code)
	}
	expectPush(true)
	checkRoster(other, []string{"modules", "module.volc"}, true, true)
	checkDefaultFeatures(other, []string{"modules", "module.volc", "example_feature"}, []string{"module.briefing"})

	sendStatus(`{"pending_restart":false,"module_features":[],"capabilities":[]}`, true)
	checkRoster(other, nil, false, false)
	checkDefaultFeatures(other, []string{"example_feature"}, []string{"modules", "module.volc"})

	otherHello.Features = []string{"modules", "module.voice"}
	b = connect(otherToken, otherHello)
	expectPush(true)
	checkRoster(other, []string{"modules", "module.voice"}, false, false)
	// Dispatch already checked the old socket before the replacement handshake took over.
	busEvents[assistantwire.EventManagerStatus](h, old, json.RawMessage(`{"pending_restart":true,"module_features":["modules","module.volc"],"capabilities":["feed_tail"]}`))
	expectPush(false)
	checkRoster(other, []string{"modules", "module.voice"}, false, false)

	otherHello.Features = []string{"modules", "module.voice", "module.volc"}
	if err := b.call(assistantwire.MethodHello, otherHello, nil); err != nil {
		t.Fatal(err)
	}
	expectPush(true) // Legacy peers may repeat hello with only its features changed.
	checkRoster(other, []string{"modules", "module.voice", "module.volc"}, false, false)
}

func TestManagersReportModuleFeaturesPerAssistant(t *testing.T) {
	h := newTestHub(t)
	h.bus.idents = newMemManagerStore()
	srv := httptest.NewServer(h.routes())
	t.Cleanup(srv.Close)
	const primary, other, legacy = assistantwire.AssistantID, "m-other", "m-legacy"
	for _, id := range []string{primary, other, legacy} {
		busToken(t, h, id, id)
	}
	helloManager(t, h, primary, "modules", "module.personal-todos", "module.task-workspace", "module.voice", "example_feature")
	b := helloManager(t, h, other, "modules", "module.voice")
	old := helloManager(t, h, legacy, "module.voice") // a flag without the marker does not populate the roster
	reportFrom(t, h, old, volcReport(true))

	checkRoster := func(otherOnline bool, otherFeatures string) {
		t.Helper()
		var roster struct {
			Managers []struct {
				ID             string          `json:"id"`
				Online         bool            `json:"online"`
				ModuleFeatures json.RawMessage `json:"module_features"`
			} `json:"managers"`
		}
		if code := managersDo(t, h, srv, http.MethodGet, "/api/v1/managers", nil, &roster); code != http.StatusOK {
			t.Fatalf("roster HTTP %d", code)
		}
		want := map[string]string{
			primary: `["modules","module.personal-todos","module.task-workspace","module.voice"]`,
			other:   otherFeatures,
			legacy:  "",
		}
		for _, m := range roster.Managers {
			features, known := want[m.ID]
			wantOnline := m.ID != other || otherOnline
			if !known || m.Online != wantOnline || string(m.ModuleFeatures) != features {
				t.Errorf("manager %s: online = %t, module_features = %q, want online = %t, module_features = %q", m.ID, m.Online, string(m.ModuleFeatures), wantOnline, features)
			}
			delete(want, m.ID)
		}
		if len(want) != 0 {
			t.Errorf("missing managers: %v", want)
		}
	}
	checkRoster(true, `["modules","module.voice"]`)

	app := &client{out: make(chan []byte, 32), urlFeatures: map[string]bool{"managers": true}}
	addTestClient(h, app)
	updateReport := func(r extwire.Report, wantRefresh bool) {
		t.Helper()
		reportFrom(t, h, b, r)
		refreshed := false
		for len(app.out) > 0 {
			if string(<-app.out) == `{"type":"managers"}` {
				refreshed = true
			}
		}
		if refreshed != wantRefresh {
			t.Errorf("report %v: roster refreshed = %t, want %t", r.Modules, refreshed, wantRefresh)
		}
	}
	on := extwire.Report{Modules: []extwire.ModuleProvider{
		{ID: "volc", On: true}, {ID: "voice", On: false}, {ID: "task-workspace", On: true},
	}}
	updateReport(on, true)
	checkRoster(true, `["modules","module.volc"]`)
	wantFeatures(t, "default hello after another manager reports", h.hello().Features,
		[]string{"modules", "module.personal-todos", "module.task-workspace", "module.voice", "example_feature"}, []string{"module.volc"})
	updateReport(on, false)

	status, err := json.Marshal(assistantwire.ManagerStatus{ModuleFeatures: []string{"modules", "module.voice", "module.briefing"}})
	if err != nil {
		t.Fatal(err)
	}
	busEvents[assistantwire.EventManagerStatus](h, b, status)
	select {
	case raw := <-app.out:
		if string(raw) != `{"type":"managers"}` {
			t.Fatalf("unexpected status push: %s", raw)
		}
	default:
		t.Fatal("missing managers invalidation for live module features")
	}
	checkRoster(true, `["modules","module.briefing","module.volc"]`) // On adds volc, and off masks voice.
	wantFeatures(t, "default hello after another manager updates", h.hello().Features,
		[]string{"module.voice"}, []string{"module.volc", "module.briefing"})

	managerGone(h, other)
	checkRoster(false, "")
	b = helloManager(t, h, other, "modules", "module.voice")
	checkRoster(true, `["modules","module.volc"]`) // the last report is kept until the assistant reports again
	updateReport(extwire.Report{Modules: []extwire.ModuleProvider{{ID: "volc"}, {ID: "voice"}}}, true)
	checkRoster(true, `["modules"]`)

	if code := managersDo(t, h, srv, http.MethodPatch, "/api/v1/managers/"+legacy, map[string]bool{"default": true}, nil); code != http.StatusOK {
		t.Fatalf("setting the default manager: HTTP %d", code)
	}
	wantFeatures(t, "hello with a default manager that predates the marker", h.hello().Features,
		[]string{"module.voice"}, []string{"modules", "module.volc", "module.personal-todos", "module.task-workspace"})
}
