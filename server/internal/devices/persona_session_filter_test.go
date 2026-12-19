package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

type personaFilterTestStore struct{ dirsStore }

func (s personaFilterTestStore) OlderPersonaStarts(_ context.Context, machine string) ([]string, error) {
	return []string{machine + "-old-start"}, nil
}

func supportPersonaFilter(m *Machine) {
	m.mu.Lock()
	m.info.Protocol = nodeproto.Version
	m.info.Capabilities = []string{nodeproto.PersonaStartedSessionsOnly}
	m.mu.Unlock()
}

func TestPersonaSessionFilterOverridesAllMachineDefaults(t *testing.T) {
	d, store, first, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	second := newMachine(d, MachineConfig{ID: "other", PersonaStartedSessionsOnly: true})
	if first.personaSessionFilter(t.Context()) || !second.personaSessionFilter(t.Context()) {
		t.Fatal("unset manager preference should keep the two file defaults")
	}
	for _, m := range []*Machine{first, second} {
		f := connectDirsNode(t, m)
		supportPersonaFilter(m)
		if err := d.opts.Store.PutSetting(t.Context(), personaSessionFilterKey, true); err != nil {
			t.Fatal(err)
		}
		m.applyPersonaSessionFilter(t.Context())
		m.configureNode(t.Context(), m.peer, nil, true)
		if err := d.opts.Store.PutSetting(t.Context(), personaSessionFilterKey, false); err != nil {
			t.Fatal(err)
		}
		m.applyPersonaSessionFilter(t.Context())
		f.mu.Lock()
		const key = "persona_started_sessions_only"
		wantOlder := `["` + m.cfg.ID + `-old-start"]`
		if len(f.configure) != 3 || string(f.configure[0][key]) != "true" || string(f.configure[0]["older_persona_starts"]) != wantOlder ||
			string(f.configure[1][key]) != "true" || string(f.configure[2][key]) != "false" {
			t.Errorf("%s live and reconnect configurations = %v", m.cfg.ID, f.configure)
		}
		f.mu.Unlock()
	}
}

// Legacy global routes (#18480) stay functional as the inherited default for computers without their own setting.
func TestPersonaSessionFilterRoutes(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	f := connectDirsNode(t, m)
	supportPersonaFilter(m)
	mux := d.Handler(http.NotFoundHandler())
	const path = "/api/v1/machines/persona-session-filter"
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK || body["configured"] != false || body["on"] != false {
		t.Fatalf("unset filter = %d %v", code, body)
	}
	if code, _ := call(t, mux, "PUT", path, `{}`); code != http.StatusBadRequest {
		t.Fatalf("missing on = %d", code)
	}
	req := httptest.NewRequest("PUT", path, strings.NewReader(`{"on":true}`))
	req.Header.Set(assistantwire.RoleHeader, "answer")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("an answer-only device changed the filter: %d", rec.Code)
	}
	for i, choice := range []struct {
		json string
		on   bool
	}{{`{"on":true}`, true}, {`{"on":false}`, false}} {
		if code, body := call(t, mux, "PUT", path, choice.json); code != http.StatusOK || body["configured"] != true || body["on"] != choice.on {
			t.Fatalf("save filter = %d %v", code, body)
		}
		if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK || body["configured"] != true || body["on"] != choice.on {
			t.Fatalf("saved filter = %d %v", code, body)
		}
		eventually(t, 2*time.Second, "the computer configured with the switch", func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return len(f.configure) == i+1 && string(f.configure[i]["persona_started_sessions_only"]) == map[bool]string{true: "true", false: "false"}[choice.on]
		})
		if got := d.host().broadcastsOf("persona_session_filter"); len(got) != i+1 {
			t.Fatalf("apps told %d times, want %d", len(got), i+1)
		}
	}
}

// Per-computer switch (#26244): each computer has its own setting overriding legacy global and config file defaults,
// toggling one computer leaves every other computer untouched, pushes node.configure only to that computer's node,
// sends each computer's own value on reconnect and state.load, and broadcasts machine_id.
func TestMachinePersonaSessionFilterIsolationInheritanceAndReconnect(t *testing.T) {
	d, store, first, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	second := newMachine(d, MachineConfig{ID: "other", Name: "Other", Kind: kindLink, PersonaStartedSessionsOnly: true})
	d.addEntry(second)

	f1 := connectDirsNode(t, first)
	f2 := connectDirsNode(t, second)
	supportPersonaFilter(first)
	supportPersonaFilter(second)
	mux := d.Handler(http.NotFoundHandler())

	firstPath := "/api/v1/machines/" + first.cfg.ID + "/persona-session-filter"
	secondPath := "/api/v1/machines/" + second.cfg.ID + "/persona-session-filter"
	const legacyPath = "/api/v1/machines/persona-session-filter"
	const key = "persona_started_sessions_only"

	// 1. No stored setting yet: each computer inherits its own config file default with source="default".
	if code, body := call(t, mux, "GET", firstPath, ""); code != http.StatusOK || body["on"] != false || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("first initial = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", secondPath, ""); code != http.StatusOK || body["on"] != true || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("second initial = %d %v", code, body)
	}

	// 2. Legacy global default overrides file defaults for computers without a per-computer setting, still source="default".
	if code, _ := call(t, mux, "PUT", legacyPath, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("legacy PUT off = %d", code)
	}
	if code, body := call(t, mux, "GET", firstPath, ""); code != http.StatusOK || body["on"] != false || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("first inheriting legacy off = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", secondPath, ""); code != http.StatusOK || body["on"] != false || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("second inheriting legacy off = %d %v", code, body)
	}
	eventually(t, 2*time.Second, "both computers inherit legacy off", func() bool {
		f1.mu.Lock()
		n1 := len(f1.configure)
		f1.mu.Unlock()
		f2.mu.Lock()
		n2 := len(f2.configure)
		f2.mu.Unlock()
		return n1 == 1 && n2 == 1
	})

	// 3. Enabling only on first: first becomes {on:true, source:"machine"}, second stays {on:false, source:"default"},
	// only first receives node.configure (with older_persona_starts), and the broadcast carries machine_id.
	if code, body := call(t, mux, "PUT", firstPath, `{"on":true}`); code != http.StatusOK || body["on"] != true || body["source"] != string(devicewire.PersonaSessionFilterSourceMachine) {
		t.Fatalf("first PUT on = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", firstPath, ""); code != http.StatusOK || body["on"] != true || body["source"] != string(devicewire.PersonaSessionFilterSourceMachine) {
		t.Fatalf("first GET after PUT = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", secondPath, ""); code != http.StatusOK || body["on"] != false || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("second GET must stay unchanged = %d %v", code, body)
	}
	eventually(t, 2*time.Second, "only first configured on", func() bool {
		f1.mu.Lock()
		defer f1.mu.Unlock()
		return len(f1.configure) == 2 &&
			string(f1.configure[1][key]) == "true" &&
			string(f1.configure[1]["older_persona_starts"]) == `["`+first.cfg.ID+`-old-start"]`
	})
	f2.mu.Lock()
	if len(f2.configure) != 1 {
		t.Fatalf("second received unexpected configure calls after toggling first: %v", f2.configure)
	}
	f2.mu.Unlock()

	broadcasts := d.host().broadcastsOf("persona_session_filter")
	if len(broadcasts) != 2 {
		t.Fatalf("broadcasts = %d, want 2 (%s)", len(broadcasts), broadcasts)
	}
	var ev struct {
		Type      string `json:"type"`
		MachineID string `json:"machine_id"`
	}
	if err := json.Unmarshal(broadcasts[1], &ev); err != nil || ev.MachineID != first.cfg.ID {
		t.Fatalf("per-machine broadcast = %s (err=%v), want machine_id=%q", broadcasts[1], err, first.cfg.ID)
	}

	// 4. Changing legacy global default to true affects second (inherited), but NOT first (which has its own setting).
	if code, _ := call(t, mux, "PUT", firstPath, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("first PUT off = %d", code)
	}
	eventually(t, 2*time.Second, "first configured off", func() bool {
		f1.mu.Lock()
		defer f1.mu.Unlock()
		return len(f1.configure) == 3 && string(f1.configure[2][key]) == "false"
	})
	if code, _ := call(t, mux, "PUT", legacyPath, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("legacy PUT on = %d", code)
	}
	eventually(t, 2*time.Second, "second inherits legacy on", func() bool {
		f2.mu.Lock()
		defer f2.mu.Unlock()
		return len(f2.configure) == 2 &&
			string(f2.configure[1][key]) == "true" &&
			string(f2.configure[1]["older_persona_starts"]) == `["`+second.cfg.ID+`-old-start"]`
	})
	if code, body := call(t, mux, "GET", firstPath, ""); code != http.StatusOK || body["on"] != false || body["source"] != string(devicewire.PersonaSessionFilterSourceMachine) {
		t.Fatalf("first must keep its own off over legacy on = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", secondPath, ""); code != http.StatusOK || body["on"] != true || body["source"] != string(devicewire.PersonaSessionFilterSourceDefault) {
		t.Fatalf("second must inherit legacy on = %d %v", code, body)
	}
	f1.mu.Lock()
	if len(f1.configure) != 3 {
		t.Fatalf("first received unexpected configure from legacy default change: %v", f1.configure)
	}
	f1.mu.Unlock()

	// 5. Reconnect (configureNode) and state.load send each computer its own effective setting.
	first.configureNode(t.Context(), first.peer, nil, true)
	second.configureNode(t.Context(), second.peer, nil, true)
	f1.mu.Lock()
	if len(f1.configure) != 4 || string(f1.configure[3][key]) != "false" {
		t.Fatalf("first reconnect configure = %v, want false", f1.configure)
	}
	f1.mu.Unlock()
	f2.mu.Lock()
	if len(f2.configure) != 3 || string(f2.configure[2][key]) != "true" {
		t.Fatalf("second reconnect configure = %v, want true", f2.configure)
	}
	f2.mu.Unlock()

	rawFirstLoad, err := first.onRequest(t.Context(), "state.load", nil)
	if err != nil {
		t.Fatalf("first state.load: %v", err)
	}
	if _, hasOlder := rawFirstLoad.(map[string]any)["older_persona_starts"]; hasOlder {
		t.Fatalf("first state.load should omit older_persona_starts when off: %v", rawFirstLoad)
	}
	rawSecondLoad, err := second.onRequest(t.Context(), "state.load", nil)
	if err != nil {
		t.Fatalf("second state.load: %v", err)
	}
	gotOlder, _ := rawSecondLoad.(map[string]any)["older_persona_starts"].([]string)
	if !slices.Equal(gotOlder, []string{second.cfg.ID + "-old-start"}) {
		t.Fatalf("second state.load older_persona_starts = %v, want [%s-old-start]", gotOlder, second.cfg.ID)
	}
}

// The switch's push and a connection's handoff both send node.configure under configureMu and personaFilterMu, and
// take them in the same order: pushing through m.call while holding personaFilterMu would wait for configureMu, held
// by a handoff that waits for personaFilterMu, and neither would ever send.
func TestPersonaSessionFilterPushAndHandoffDoNotDeadlock(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	connectDirsNode(t, m)
	supportPersonaFilter(m)
	m.mu.Lock()
	m.info.Capabilities = append(slices.Clone(nodeproto.Required), nodeproto.PersonaStartedSessionsOnly)
	peer := m.peer
	m.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for range 300 {
			wg.Add(2)
			go func() { defer wg.Done(); m.configureConnectedNode(t.Context(), peer, time.Now(), true) }()
			go func() { defer wg.Done(); m.applyPersonaSessionFilter(t.Context()) }()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the switch's push and a handoff wait for each other")
	}
}

func TestMachinePersonaSessionFilterValidationAndAuth(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	mux := d.Handler(http.NotFoundHandler())

	// Unknown computer returns 404 for both GET and PUT.
	if code, _ := call(t, mux, "GET", "/api/v1/machines/missing/persona-session-filter", ""); code != http.StatusNotFound {
		t.Fatalf("unknown machine GET = %d, want 404", code)
	}
	if code, _ := call(t, mux, "PUT", "/api/v1/machines/missing/persona-session-filter", `{"on":true}`); code != http.StatusNotFound {
		t.Fatalf("unknown machine PUT = %d, want 404", code)
	}

	path := "/api/v1/machines/" + m.cfg.ID + "/persona-session-filter"
	if code, _ := call(t, mux, "PUT", path, `{}`); code != http.StatusBadRequest {
		t.Fatalf("missing on = %d, want 400", code)
	}
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"on":true}`))
	req.Header.Set(assistantwire.RoleHeader, "answer")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("answer-only device PUT = %d, want 403", rec.Code)
	}
}

// The machine filter state carries the node's hidden/total counts for the Work tab chip only while the filter is on
// and the node has reported accounting; older nodes (no counts) omit the fields.
func TestMachinePersonaSessionFilterHiddenCounts(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	connectDirsNode(t, m) // the fake answers sessions.list without persona_filter, like an older node
	supportPersonaFilter(m)
	mux := d.Handler(http.NotFoundHandler())
	path := "/api/v1/machines/" + m.cfg.ID + "/persona-session-filter"

	// Filter off and no accounting: no count fields.
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK {
		t.Fatalf("initial GET = %d %v", code, body)
	} else if body["on"] != false {
		t.Fatalf("initial on = %v", body["on"])
	} else if _, ok := body["hidden_count"]; ok {
		t.Fatalf("off filter must omit counts: %v", body)
	}

	// Enabling stores the machine choice; the async count refresh against the fake leaves counts unknown.
	if code, body := call(t, mux, "PUT", path, `{"on":true}`); code != http.StatusOK || body["on"] != true {
		t.Fatalf("PUT on = %d %v", code, body)
	}
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK {
		t.Fatalf("GET on before accounting = %d %v", code, body)
	} else if _, ok := body["hidden_count"]; ok {
		t.Fatalf("unknown accounting must omit counts: %v", body)
	}

	// The connect-time sessions.list accounting arrives (newer node): the GET projects it.
	m.notePersonaFilterCounts(&devicewire.PersonaFilterCounts{On: true, Total: 5, Shown: 2, Hidden: 3})
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK {
		t.Fatalf("GET with counts = %d %v", code, body)
	} else if body["hidden_count"].(float64) != 3 || body["total_count"].(float64) != 5 {
		t.Fatalf("counts = %v, want hidden 3 total 5", body)
	}

	// A zero hidden count is still reported (pointer field), so the chip can say "0 hidden".
	m.notePersonaFilterCounts(&devicewire.PersonaFilterCounts{On: true, Total: 2, Shown: 2, Hidden: 0})
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK {
		t.Fatalf("GET zero counts = %d %v", code, body)
	} else if h, ok := body["hidden_count"].(float64); !ok || h != 0 {
		t.Fatalf("zero hidden count = %v", body["hidden_count"])
	}

	// Turning the filter off removes the counts from the response even though the cache stays.
	if code, _ := call(t, mux, "PUT", path, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("PUT off = %d", code)
	}
	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK || body["on"] != false {
		t.Fatalf("GET off = %d %v", code, body)
	} else if _, ok := body["hidden_count"]; ok {
		t.Fatalf("off filter must omit counts: %v", body)
	}
}

// Finding 2 regression: the PUT broadcasts the switch immediately, while the count refresh runs afterward. When the
// node's sessions.list then reports accounting, the hub must emit a second machine-scoped persona_session_filter
// event so an already-open Work chip whose first GET missed the counts refetches and shows them.
func TestMachinePersonaSessionFilterCountRefreshBroadcast(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	f := connectDirsNode(t, m)
	supportPersonaFilter(m)
	// The post-PUT count refresh's sessions.list answers with fresh accounting.
	f.personaFilter = &devicewire.PersonaFilterCounts{On: true, Total: 7, Shown: 4, Hidden: 3}
	mux := d.Handler(http.NotFoundHandler())
	path := "/api/v1/machines/" + m.cfg.ID + "/persona-session-filter"

	if code, body := call(t, mux, "PUT", path, `{"on":true}`); code != http.StatusOK || body["on"] != true {
		t.Fatalf("PUT on = %d %v", code, body)
	}

	eventually(t, 5*time.Second, "a second machine-scoped broadcast after the count refresh", func() bool {
		n := 0
		for _, raw := range d.host().broadcastsOf("persona_session_filter") {
			var ev struct {
				MachineID string `json:"machine_id"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.MachineID == m.cfg.ID {
				n++
			}
		}
		return n >= 2 // the immediate switch broadcast plus the post-refresh counts broadcast
	})

	if code, body := call(t, mux, "GET", path, ""); code != http.StatusOK {
		t.Fatalf("GET after refresh = %d %v", code, body)
	} else if body["hidden_count"].(float64) != 3 || body["total_count"].(float64) != 7 {
		t.Fatalf("projected counts = %v, want hidden 3 total 7", body)
	}
}

// Finding 4: detaching a connection clears the cached counts so a reconnect to a node that omits the field does not
// show the previous connection's numbers.
func TestMachinePersonaFilterCountsClearedOnDetach(t *testing.T) {
	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	connectDirsNode(t, m)
	m.notePersonaFilterCounts(&devicewire.PersonaFilterCounts{On: true, Total: 9, Shown: 2, Hidden: 7})
	if c := m.personaFilterCountsSnapshot(); c == nil || c.Hidden != 7 {
		t.Fatalf("seeded counts = %+v", c)
	}
	m.detach(errOffline, false)
	if c := m.personaFilterCountsSnapshot(); c != nil {
		t.Fatalf("counts not cleared after detach: %+v", c)
	}
}

// Round-2 finding 1 (server side): a GET for an on filter with missing/stale cache schedules a coalesced background
// sessions.list refresh; after the node's hidden total changes (a hidden session starts/exits with no visible-list
// push), a later GET plus the machine broadcast observes the new count. This must pass against the real server
// cache/refresh path, not a mocked web fetch.
func TestMachinePersonaFilterGetTriggersCountRefresh(t *testing.T) {
	oldTTL := personaFilterCountsTTL
	personaFilterCountsTTL = 0 // force the stale check on every GET in this test
	t.Cleanup(func() { personaFilterCountsTTL = oldTTL })

	d, store, m, _ := dirsHub(t)
	d.opts.Store = personaFilterTestStore{dirsStore{store}}
	f := connectDirsNode(t, m)
	supportPersonaFilter(m)
	f.personaFilter = &devicewire.PersonaFilterCounts{On: true, Total: 7, Shown: 4, Hidden: 3}
	if err := d.opts.Store.PutSetting(t.Context(), personaSessionFilterMachineKey(m.cfg.ID), true); err != nil {
		t.Fatal(err)
	}
	mux := d.Handler(http.NotFoundHandler())
	path := "/api/v1/machines/" + m.cfg.ID + "/persona-session-filter"

	beforeBroadcasts := len(d.host().broadcastsOf("persona_session_filter"))

	// The first GET may answer before the async refresh lands; the triggered refresh stores the node accounting and
	// broadcasts, so polling GETs eventually expose hidden=3.
	eventually(t, 5*time.Second, "GET exposes the refreshed hidden count", func() bool {
		code, body := call(t, mux, "GET", path, "")
		if code != http.StatusOK {
			return false
		}
		h, ok := body["hidden_count"].(float64)
		return ok && h == 3
	})
	if got := len(d.host().broadcastsOf("persona_session_filter")); got <= beforeBroadcasts {
		t.Fatalf("expected a count-change broadcast after the GET refresh: before=%d after=%d", beforeBroadcasts, got)
	}

	// The node's hidden inventory changes without a visible-list push; the next stale GET triggers a refresh that
	// observes the new hidden total.
	f.mu.Lock()
	f.personaFilter = &devicewire.PersonaFilterCounts{On: true, Total: 10, Shown: 1, Hidden: 9}
	f.mu.Unlock()
	eventually(t, 5*time.Second, "GET exposes the changed hidden count", func() bool {
		code, body := call(t, mux, "GET", path, "")
		if code != http.StatusOK {
			return false
		}
		h, ok := body["hidden_count"].(float64)
		return ok && h == 9
	})
}
