//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agentprefs"
	"github.com/nwverse/persona/server/internal/assistant/botmuxowner"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

type agentsDisplayStore struct {
	*settingsBoardStore
	fail bool
}

func (st *agentsDisplayStore) PutSettingIfUnset(_ context.Context, key string, value any) error {
	st.smu.Lock()
	defer st.smu.Unlock()
	if st.fail {
		return errors.New("offline")
	}
	if _, ok := st.settings[key]; !ok {
		st.settings[key], _ = json.Marshal(value)
	}
	return nil
}
func TestAgentsDisplayDefaultsRolesAndMigration(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	call := func(method, body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, method, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	if code, got := call("GET", "", roleAnswer); code != 200 || !got.ShowBotmux || got.Configured || got.UseHerdrTabName {
		t.Fatalf("default: %d %+v", code, got)
	}
	if code, _ := call("PUT", `{"show_botmux":false}`, roleAnswer); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _ := call("PUT", `{"use_herdr_tab_name":true}`, roleAnswer); code != http.StatusForbidden {
		t.Fatal(code)
	}
	for _, body := range []string{`{}`, `{"show_botmux":null}`, `{"show_botmux":"false"}`, `{"use_herdr_tab_name":"true"}`,
		`{"use_herdr_tab_name":null}`, `{"use_herdr_tab_name":true,"show_botmux":false}`, `{"use_herdr_tab_name":true,"only_if_unset":true}`, `nope`} {
		if code, _ := call("PUT", body, roleFull); code != 400 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	st.fail = true
	if code, _ := call("PUT", `{"show_botmux":false,"only_if_unset":true}`, roleFull); code != 503 {
		t.Fatal(code)
	}
	st.fail = false
	if code, got := call("GET", "", roleFull); code != 200 || got.Configured {
		t.Fatalf("failed save persisted: %d %+v", code, got)
	}
	if code, got := call("PUT", `{"show_botmux":false,"only_if_unset":true}`, roleFull); code != 200 || got.ShowBotmux || !got.Configured {
		t.Fatalf("migration: %d %+v", code, got)
	}
	if code, got := call("PUT", `{"show_botmux":true}`, roleFull); code != 200 || !got.ShowBotmux || !got.Configured {
		t.Fatalf("explicit: %d %+v", code, got)
	}
	if code, got := call("PUT", `{"show_botmux":false,"only_if_unset":true}`, roleFull); code != 200 || !got.ShowBotmux || !got.Configured {
		t.Fatalf("explicit lost: %d %+v", code, got)
	}
	// The value belongs to the store, not a service cache.
	other, _ := navigationService(t, st)
	got, err := other.agentPrefs().ReadDisplay(context.Background())
	if err != nil || !got.ShowBotmux || !got.Configured {
		t.Fatalf("second service: %+v %v", got, err)
	}
}

func TestAgentsDisplayHerdrNamePersistsAcrossServices(t *testing.T) {
	database := todoTestDB(t)
	a, _ := navigationService(t, database)
	b, _ := navigationService(t, database)
	ctx := context.Background()
	path := "/api/v1/agents/display-settings"
	if a.useHerdrTabName(ctx) || b.useHerdrTabName(ctx) {
		t.Fatal("herdr names should be opt-in")
	}
	if w := boardCall(a, "PUT", path, `{"use_herdr_tab_name":true}`, roleFull); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	if got, err := b.agentPrefs().ReadDisplay(ctx); err != nil || !got.UseHerdrTabName || !got.ShowBotmux || got.Configured {
		t.Fatalf("saved name preference affected the botmux default: %+v %v", got, err)
	}
	if w := boardCall(b, "PUT", path, `{"show_botmux":false,"only_if_unset":true}`, roleFull); w.Code != 200 || !a.useHerdrTabName(ctx) {
		t.Fatalf("botmux migration lost the name preference: %d %s", w.Code, w.Body)
	}
	if w := boardCall(b, "PUT", path, `{"use_herdr_tab_name":false}`, roleFull); w.Code != 200 {
		t.Fatalf("disable: %d %s", w.Code, w.Body)
	}
	if got, err := a.agentPrefs().ReadDisplay(ctx); err != nil || got.UseHerdrTabName || got.ShowBotmux || !got.Configured {
		t.Fatalf("saved opt-out: %+v %v", got, err)
	}
}
func TestAgentsDisplayConcurrentMigration(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			w := boardCall(s, "PUT", "/api/v1/agents/display-settings", `{"show_botmux":false,"only_if_unset":true}`, roleFull)
			if w.Code != 200 {
				t.Errorf("migration: %d", w.Code)
			}
		}()
		go func() {
			defer wg.Done()
			w := boardCall(s, "PUT", "/api/v1/agents/display-settings", `{"show_botmux":true}`, roleFull)
			if w.Code != 200 {
				t.Errorf("explicit: %d", w.Code)
			}
		}()
	}
	wg.Wait()
	got, err := s.agentPrefs().ReadDisplay(context.Background())
	if err != nil || !got.ShowBotmux || !got.Configured {
		t.Fatalf("explicit choice lost: %+v %v", got, err)
	}
}

// This exercises the actual INSERT ON CONFLICT boundary across two manager
// connections, rather than relying on a process-local mutex.
func TestAgentsDisplayDatabaseConcurrentMigration(t *testing.T) {
	dsn := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	one, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	two, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()
	var before json.RawMessage
	had, err := one.TakeSetting(ctx, agentprefs.AgentsShowBotmuxKeyForTest, &before)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if had {
			_ = one.PutSetting(ctx, agentprefs.AgentsShowBotmuxKeyForTest, before)
		} else {
			var discard json.RawMessage
			_, _ = one.TakeSetting(ctx, agentprefs.AgentsShowBotmuxKeyForTest, &discard)
		}
	}()
	a, _ := navigationService(t, one)
	b, _ := navigationService(t, two)
	got, err := a.agentPrefs().ReadDisplay(ctx)
	if err != nil || got.Configured || !got.ShowBotmux {
		t.Fatalf("unset: %+v %v", got, err)
	}
	w := boardCall(a, "PUT", "/api/v1/agents/display-settings", `{"show_botmux":false,"only_if_unset":true}`, roleFull)
	if w.Code != 200 {
		t.Fatalf("migrate: %d %s", w.Code, w.Body)
	}
	got, err = b.agentPrefs().ReadDisplay(ctx)
	if err != nil || !got.Configured || got.ShowBotmux {
		t.Fatalf("other connection: %+v %v", got, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			w := boardCall(a, "PUT", "/api/v1/agents/display-settings", `{"show_botmux":false,"only_if_unset":true}`, roleFull)
			if w.Code != 200 {
				t.Errorf("migration: %d %s", w.Code, w.Body)
			}
		}()
		go func() {
			defer wg.Done()
			w := boardCall(b, "PUT", "/api/v1/agents/display-settings", `{"show_botmux":true}`, roleFull)
			if w.Code != 200 {
				t.Errorf("explicit: %d %s", w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	got, err = a.agentPrefs().ReadDisplay(ctx)
	if err != nil || !got.Configured || !got.ShowBotmux {
		t.Fatalf("concurrent explicit lost: %+v %v", got, err)
	}
}

// The list's sort and Filter switches (docs/protocol/protocol.md "Agents display settings"): off unless manager.json's
// agents section turns them on; a saved choice, either way, wins over that initial value.
func TestAgentsDisplaySortAndFilterSwitches(t *testing.T) {
	on := true
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	call := func(s *Service, method, body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, method, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	if code, got := call(s, "GET", "", roleAnswer); code != 200 || got.SortByActivity || got.ShowFilter {
		t.Fatalf("no config, nothing saved: %d %+v", code, got)
	}
	for _, body := range []string{`{"sort_by_activity":true}`, `{"show_filter":true}`} {
		if code, _ := call(s, "PUT", body, roleAnswer); code != http.StatusForbidden {
			t.Fatalf("%s: %d", body, code)
		}
	}
	for _, body := range []string{`{"sort_by_activity":"yes"}`, `{"show_filter":null}`, `{"sort_by_activity":true,"show_filter":true}`,
		`{"sort_by_activity":true,"show_botmux":false}`, `{"sort_by_activity":true,"only_if_unset":true}`} {
		if code, _ := call(s, "PUT", body, roleFull); code != 400 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	if code, got := call(s, "PUT", `{"sort_by_activity":true}`, roleFull); code != 200 || !got.SortByActivity || got.ShowFilter || got.Configured || !got.ShowBotmux {
		t.Fatalf("sort on: %d %+v", code, got)
	}
	if code, got := call(s, "PUT", `{"show_filter":true}`, roleFull); code != 200 || !got.SortByActivity || !got.ShowFilter {
		t.Fatalf("filter on: %d %+v", code, got)
	}
	other, _ := navigationService(t, st)
	if got, err := other.agentPrefs().ReadDisplay(context.Background()); err != nil || !got.SortByActivity || !got.ShowFilter {
		t.Fatalf("second service: %+v %v", got, err)
	}

	// manager.json's initial values: used until the user saves, and an explicit "off" beats an initial "on".
	fresh := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	c, hub2 := navigationService(t, fresh)
	hub2.Hub.(*fakeHub).hello.Agents.SortByActivity, hub2.Hub.(*fakeHub).hello.Agents.ShowFilter = &on, &on
	if code, got := call(c, "GET", "", roleAnswer); code != 200 || !got.SortByActivity || !got.ShowFilter || got.Configured {
		t.Fatalf("configured default: %d %+v", code, got)
	}
	if code, got := call(c, "PUT", `{"sort_by_activity":false}`, roleFull); code != 200 || got.SortByActivity || !got.ShowFilter {
		t.Fatalf("explicit off lost to the config: %d %+v", code, got)
	}
	if code, got := call(c, "GET", "", roleAnswer); code != 200 || got.SortByActivity || !got.ShowFilter {
		t.Fatalf("explicit off after reload: %d %+v", code, got)
	}
}

func TestAgentsDisplayKeepSeenUnread(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	call := func(s *Service, method, body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, method, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	// Default off for fresh hubs and answer-only readers.
	if code, got := call(s, "GET", "", roleAnswer); code != 200 || got.KeepSeenUnread {
		t.Fatalf("default: %d %+v", code, got)
	}
	// Only full access may change it.
	if code, _ := call(s, "PUT", `{"keep_seen_unread":true}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("answer role PUT: %d", code)
	}
	// Invalid payloads and multi-field writes are rejected.
	for _, body := range []string{
		`{"keep_seen_unread":"yes"}`,
		`{"keep_seen_unread":null}`,
		`{"keep_seen_unread":true,"show_botmux":true}`,
		`{"keep_seen_unread":true,"only_if_unset":true}`,
	} {
		if code, _ := call(s, "PUT", body, roleFull); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, code)
		}
	}
	// Turning on persists across services without mutating unrelated fields.
	if code, got := call(s, "PUT", `{"keep_seen_unread":true}`, roleFull); code != 200 || !got.KeepSeenUnread || got.Configured || !got.ShowBotmux {
		t.Fatalf("enable: %d %+v", code, got)
	}
	other, _ := navigationService(t, st)
	if got, err := other.agentPrefs().ReadDisplay(context.Background()); err != nil || !got.KeepSeenUnread {
		t.Fatalf("other service read: %+v %v", got, err)
	}
	// Turning back off persists cleanly.
	if code, got := call(s, "PUT", `{"keep_seen_unread":false}`, roleFull); code != 200 || got.KeepSeenUnread {
		t.Fatalf("disable: %d %+v", code, got)
	}
}

// ownerDevs is a fleet of computers whose nodes take node.configure and answer botmux.owner_candidates.
type ownerDevs struct {
	Devices
	machines []devices.Summary
	answers  map[string]proto.BotmuxOwnerCandidates // by machine; missing: an older node (unknown method)

	mu         sync.Mutex
	configured map[string][]string // machine → the botmux_owner_union_id values it was handed, in order
}

func (d *ownerDevs) List() []devices.Summary    { return d.machines }
func (d *ownerDevs) Has(id string) bool         { return true }
func (d *ownerDevs) Canonical(id string) string { return id }

func (d *ownerDevs) CallNode(_ context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "node.configure":
		var p struct {
			Owner *string `json:"botmux_owner_union_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Owner == nil {
			return nil, errors.New("unexpected node.configure")
		}
		d.mu.Lock()
		if d.configured == nil {
			d.configured = map[string][]string{}
		}
		d.configured[id] = append(d.configured[id], *p.Owner)
		d.mu.Unlock()
		return json.RawMessage(`{}`), nil
	case proto.MethodBotmuxOwnerCandidates:
		a, ok := d.answers[id]
		if !ok {
			return nil, errors.New("unknown method")
		}
		return json.Marshal(a)
	}
	return nil, errors.New("unexpected " + method)
}

func (d *ownerDevs) handed(id string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.configured[id]...)
}

func ownerFleet() *ownerDevs {
	return &ownerDevs{machines: []devices.Summary{{ID: "m1", Online: true}, {ID: "m2", Online: true}, {ID: "m3"}}}
}

// The id is saved trimmed with the other Agents display settings, refused unless a union_id or empty, only by full
// access, and handed to every computer online on each change; empty clears it.
func TestBotmuxOwnerUnionIDSetting(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, h := navigationService(t, st)
	h.Hub.(*fakeHub).answerApp(assistantwire.AppSettings, assistantwire.AgentsDisplayGet, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	devs := ownerFleet()
	s.devs = devs
	call := func(method, body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, method, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	w := boardCall(s, "GET", "/api/v1/agents/display-settings", "", roleAnswer)
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil || raw["botmux_owner_union_id"] != "" {
		t.Fatalf("default must carry an empty botmux_owner_union_id: %d %s", w.Code, w.Body)
	}
	if code, _ := call("PUT", `{"botmux_owner_union_id":"on_abc"}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("answer-only device: %d", code)
	}
	for _, body := range []string{`{"botmux_owner_union_id":"ou_abc"}`, `{"botmux_owner_union_id":"on_a b"}`,
		`{"botmux_owner_union_id":1}`, `{"botmux_owner_union_id":"on_abc","show_botmux":true}`,
		`{"botmux_owner_union_id":"on_abc","only_if_unset":true}`} {
		if code, _ := call("PUT", body, roleFull); code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", body, code)
		}
	}
	if code, got := call("GET", "", roleFull); code != 200 || got.BotmuxOwnerUnionID != "" {
		t.Fatalf("refused values must not be saved: %d %+v", code, got)
	}
	if devs.handed("m1") != nil {
		t.Fatalf("refused values must not be handed out: %v", devs.handed("m1"))
	}

	if code, got := call("PUT", `{"botmux_owner_union_id":"  on_abc123  "}`, roleFull); code != 200 || got.BotmuxOwnerUnionID != "on_abc123" || !got.ShowBotmux {
		t.Fatalf("save: %d %+v", code, got)
	}
	waitFor(t, "the computers online get the id", func() bool {
		return reflect.DeepEqual(devs.handed("m1"), []string{"on_abc123"}) && reflect.DeepEqual(devs.handed("m2"), []string{"on_abc123"})
	})
	if devs.handed("m3") != nil {
		t.Fatalf("an offline computer gets it when it connects, not now: %v", devs.handed("m3"))
	}
	if code, got := call("PUT", `{"botmux_owner_union_id":""}`, roleFull); code != 200 || got.BotmuxOwnerUnionID != "" {
		t.Fatalf("clear: %d %+v", code, got)
	}
	waitFor(t, "the computers online get the clearing", func() bool {
		return reflect.DeepEqual(devs.handed("m1"), []string{"on_abc123", ""})
	})
	// The other display settings are as they were.
	if code, got := call("PUT", `{"show_botmux":false}`, roleFull); code != 200 || got.ShowBotmux || got.BotmuxOwnerUnionID != "" {
		t.Fatalf("show_botmux after the owner: %d %+v", code, got)
	}
}

// A new connection is handed the id: this manager's own, or the default manager's for another manager; when it cannot
// be read the node is handed nothing (it keeps what it has, never a clearing by mistake).
func TestBotmuxOwnerUnionIDOnConnect(t *testing.T) {
	ctx := context.Background()
	ownerOf := func(calls []devicewire.NodeCall) (string, bool) {
		for _, c := range calls {
			var p struct {
				Owner *string `json:"botmux_owner_union_id"`
			}
			if c.Method == "node.configure" && json.Unmarshal(c.Params, &p) == nil && p.Owner != nil {
				return *p.Owner, true
			}
		}
		return "", false
	}
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, h := navigationService(t, st)
	s.devs = ownerFleet()
	_ = s.botmuxOwner().Save(ctx, "on_mine")

	h.Hub.(*fakeHub).answerApp(assistantwire.AppSettings, assistantwire.AgentsDisplayGet, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	if got, ok := ownerOf(s.models().NodeConnectCalls(ctx, "m1")); !ok || got != "on_mine" {
		t.Fatalf("default manager: %q %v", got, ok)
	}
	h.Hub.(*fakeHub).answerApp(assistantwire.AppSettings, assistantwire.AgentsDisplayGet, func(json.RawMessage) (any, error) {
		return map[string]any{"show_botmux": true, "botmux_owner_union_id": "on_shared"}, nil
	})
	if got, ok := ownerOf(s.models().NodeConnectCalls(ctx, "m1")); !ok || got != "on_shared" {
		t.Fatalf("another manager: %q %v", got, ok)
	}
	h.Hub.(*fakeHub).answerApp(assistantwire.AppSettings, assistantwire.AgentsDisplayGet, func(json.RawMessage) (any, error) {
		return nil, errors.New("the default manager is away")
	})
	if got, ok := ownerOf(s.models().NodeConnectCalls(ctx, "m1")); ok {
		t.Fatalf("an unreadable id must hand nothing, got %q", got)
	}
}

// Suggestions merge what the computers online found in their bots.json: ids bots name as their only person first, an
// id that is not a union_id dropped, an older node (no such method) or an offline computer adding nothing. Only full
// access may read them, and they are never saved by themselves.
func TestBotmuxOwnerCandidates(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	devs := &ownerDevs{
		machines: []devices.Summary{{ID: "m1", Online: true}, {ID: "m2", Online: true}, {ID: "m3", Online: true}, {ID: "m4"}},
		answers: map[string]proto.BotmuxOwnerCandidates{
			"m1": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_bob", Bots: 3}, {UnionID: "on_alice", Bots: 1, Sole: 1}}},
			"m2": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_alice", Bots: 2, Sole: 2}, {UnionID: "ou_not_union", Bots: 9, Sole: 9}}},
			"m4": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_offline", Bots: 5, Sole: 5}}},
		},
	}
	s.devs = devs
	if w := boardCall(s, "GET", "/api/v1/agents/botmux-owner-candidates", "", roleAnswer); w.Code != http.StatusForbidden {
		t.Fatalf("answer-only device: %d", w.Code)
	}
	start := time.Now()
	w := boardCall(s, "GET", "/api/v1/agents/botmux-owner-candidates", "", roleFull)
	var got struct{ Candidates []botmuxowner.OwnerCandidate }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("candidates: %d %s", w.Code, w.Body)
	}
	if time.Since(start) > botmuxowner.OwnerCandidatesWait {
		t.Fatalf("the fan-out took %v", time.Since(start))
	}
	want := []botmuxowner.OwnerCandidate{{UnionID: "on_alice", Bots: 3, Sole: 3, Machines: 2}, {UnionID: "on_bob", Bots: 3, Machines: 1}}
	if !reflect.DeepEqual(got.Candidates, want) {
		t.Fatalf("candidates = %+v, want %+v", got.Candidates, want)
	}
	if code, cur := func() (int, assistantwire.AgentsDisplay) {
		w := boardCall(s, "GET", "/api/v1/agents/display-settings", "", roleFull)
		var d assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		return w.Code, d
	}(); code != 200 || cur.BotmuxOwnerUnionID != "" {
		t.Fatalf("reading suggestions must not save one: %d %+v", code, cur)
	}
	for id := range devs.configured {
		t.Fatalf("reading suggestions must not configure %s", id)
	}
	ids := make([]string, 0, len(got.Candidates))
	for _, c := range got.Candidates {
		ids = append(ids, string(c.UnionID))
	}
	if !sort.SliceIsSorted(got.Candidates, func(i, j int) bool { return got.Candidates[i].Sole > got.Candidates[j].Sole }) {
		t.Fatalf("sole owners first: %v", ids)
	}
}
