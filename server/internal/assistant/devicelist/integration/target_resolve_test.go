package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

var (
	larkHostSpyMu sync.Mutex
	larkHostSpy   func(larkhost.Host) larkhost.Layer
)

func init() {
	larkhost.Provide(larkhost.ModuleID, func(h larkhost.Host) larkhost.Layer {
		larkHostSpyMu.Lock()
		cb := larkHostSpy
		larkHostSpyMu.Unlock()
		if cb != nil {
			return cb(h)
		}
		return larkhost.None{}
	})
}

func captureLarkHost(t *testing.T, svc *assistant.Service, layers ...larkhost.Layer) larkhost.Host {
	t.Helper()
	var captured larkhost.Host
	larkHostSpyMu.Lock()
	larkHostSpy = func(h larkhost.Host) larkhost.Layer {
		captured = h
		if len(layers) > 0 {
			return layers[0]
		}
		return larkhost.None{}
	}
	larkHostSpyMu.Unlock()
	t.Cleanup(func() {
		larkHostSpyMu.Lock()
		larkHostSpy = nil
		larkHostSpyMu.Unlock()
	})
	_ = svc.FeishuView(t.Context())
	if captured == nil {
		t.Fatal("failed to capture larkhost.Host from assistant.Service")
	}
	return captured
}

type localSummaryDevices struct {
	*devices.Devices
	mu        sync.Mutex
	summaries map[string]devices.Summary
	caps      map[string][]string
}

func (d *localSummaryDevices) Canonical(id string) string { return id }

func (d *localSummaryDevices) Has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.summaries[id]
	return ok
}

func (d *localSummaryDevices) Summary(id string) (devices.Summary, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.summaries[id]
	return s, ok
}

func (d *localSummaryDevices) List() []devices.Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]devices.Summary, 0, len(d.summaries))
	for _, s := range d.summaries {
		out = append(out, s)
	}
	return out
}

func (d *localSummaryDevices) NodeAnnounced(machine, capability string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.caps[machine], capability)
}

type trackRegistryStore struct {
	*platformtest.MemStore
	mu     sync.Mutex
	tracks []db.Track
	kinds  []db.TrackKind
}

func (s *trackRegistryStore) Tracks(context.Context) ([]db.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tracks), nil
}

func (s *trackRegistryStore) InsertTrack(_ context.Context, row db.Track) error {
	s.mu.Lock()
	s.tracks = append(s.tracks, row)
	s.mu.Unlock()
	return nil
}

func (s *trackRegistryStore) UpdateTrack(context.Context, db.Track, int64) (int64, error) {
	return 1, nil
}

func (s *trackRegistryStore) ArchiveTrack(context.Context, string) (bool, error) { return true, nil }

func (s *trackRegistryStore) UnarchiveTrack(context.Context, string) (bool, error) { return true, nil }

func (s *trackRegistryStore) TrackKinds(context.Context) ([]db.TrackKind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.kinds), nil
}

func (s *trackRegistryStore) InsertTrackKind(_ context.Context, k db.TrackKind) error {
	s.mu.Lock()
	s.kinds = append(s.kinds, k)
	s.mu.Unlock()
	return nil
}

const validSpaceKindConfigJSON = `{"schema":1,"template":"space","context":"track","supervision":"none","assembly":"track","attention":{"push_cap":"P1","deep_default":"quick","enter_mode":"none"}}`

func (s *trackRegistryStore) UpdateTrackKind(context.Context, db.TrackKind, int64) (int64, error) {
	return 1, nil
}

func (s *trackRegistryStore) DeleteTrackKind(context.Context, string) (bool, error) { return true, nil }

type extTrackKindsStub struct {
	assistant.ExtensionTools
	mu    sync.Mutex
	calls int
	err   error
	raw   json.RawMessage
}

func (e *extTrackKindsStub) DomainTrackKindsJSON(context.Context) (json.RawMessage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if e.err != nil {
		return nil, e.err
	}
	return e.raw, nil
}

type offlineDeviceHub struct {
	fleetTurnHub
	hello     assistant.Hello
	deviceErr atomic.Pointer[error]
}

func (h *offlineDeviceHub) Hello(context.Context) (assistant.Hello, error) {
	return h.hello, nil
}

func (h *offlineDeviceHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceDevicesList {
		h.reads.Add(1)
		if ep := h.deviceErr.Load(); ep != nil && *ep != nil {
			return nil, *ep
		}
	}
	return h.fleetTurnHub.DeviceCall(ctx, call)
}

func TestTrackRegistryShortNegativeCacheAndInvalidation(t *testing.T) {
	st := &trackRegistryStore{
		MemStore: &platformtest.MemStore{},
		tracks: []db.Track{
			{Slug: "space-a", Kind: "ext-kind-a", Title: "Space A", Template: "space", DirName: "tracks/space-a"},
		},
	}
	ext := &extTrackKindsStub{err: errors.New("extensions still starting")}
	s := assistant.New(assistant.Options{
		Hub:     &fleetTurnHub{},
		Devices: devices.New(devices.Options{}),
		Store:   func() assistant.Store { return st },
		Logf:    t.Logf,
	})
	s.SetExtensions(ext)

	getTracks := func() []assistantwire.Track {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/tracks", nil)
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant/tracks status = %d body = %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Tracks []assistantwire.Track `json:"tracks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode /api/v1/assistant/tracks: %v", err)
		}
		return out.Tracks
	}

	hasSpaceA := func(list []assistantwire.Track) bool {
		for _, tr := range list {
			if tr.Slug == "space-a" {
				return true
			}
		}
		return false
	}

	// First read while extensions are not ready yet: space-a is absent.
	if hasSpaceA(getTracks()) {
		t.Fatal("space-a should not be visible while extension track kinds returned an error")
	}

	// Immediate second read hits the 2s short negative cache rather than stampeding DB + extensions.
	_ = getTracks()
	ext.mu.Lock()
	callsDuringNegativeCache := ext.calls
	ext.mu.Unlock()
	if callsDuringNegativeCache != 1 {
		t.Fatalf("DomainTrackKindsJSON calls inside 2s negative cache = %d, want 1", callsDuringNegativeCache)
	}

	// Once extensions become ready and tracksChanged() invalidates the cache (as extmgr.publishReady does),
	// the next read immediately sees space-a without waiting 30s.
	ext.mu.Lock()
	ext.err = nil
	ext.raw = json.RawMessage(`[{"id":"ext-kind-a","title":"Ext Kind A","extension":"ext-a","config":{"schema":1,"template":"space","context":"track","supervision":"none","assembly":"track","attention":{"push_cap":"P1","deep_default":"quick","enter_mode":"none"}}}]`)
	ext.mu.Unlock()

	// Trigger tracksChanged() through the track-kinds API write path (same invalidation hook as publishReady).
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/track-kinds", bytes.NewBufferString(`{"slug":"user-kind-b","title":"User Kind B","config":`+validSpaceKindConfigJSON+`}`))
	s.ServeHTTP(rec, req)
	if rec.Code >= http.StatusMultipleChoices {
		t.Fatalf("POST /api/v1/assistant/track-kinds status = %d body = %s", rec.Code, rec.Body.String())
	}

	if !hasSpaceA(getTracks()) {
		t.Fatal("space-a missing after extension kinds recovered and cache invalidated")
	}
	ext.mu.Lock()
	calls := ext.calls
	ext.mu.Unlock()
	if calls < 2 {
		t.Fatalf("DomainTrackKindsJSON calls after invalidation = %d, want >= 2", calls)
	}
}

func TestInProcessDevicesSurviveOfflineHubBus(t *testing.T) {
	st := &trackRegistryStore{
		MemStore: &platformtest.MemStore{},
		kinds: []db.TrackKind{
			{Slug: "space", Title: "Space", Config: json.RawMessage(validSpaceKindConfigJSON), Revision: 1},
		},
		tracks: []db.Track{
			{Slug: "space-a", Kind: "space", Title: "Space A", Template: "space", DirName: "tracks/space-a"},
		},
	}
	if err := st.PutSetting(t.Context(), settings.ProfileKey, map[string]any{
		"machine_id":        "box-1",
		"machine_fallbacks": []string{"box-2"},
	}); err != nil {
		t.Fatal(err)
	}
	hub := &offlineDeviceHub{
		hello: assistant.Hello{
			Assistant: assistantwire.Placement{Machines: []string{"box-1", "box-2"}},
		},
	}
	offline := bus.ErrOffline
	hub.deviceErr.Store(&offline)
	local := &localSummaryDevices{
		Devices: devices.New(devices.Options{}),
		summaries: map[string]devices.Summary{
			"box-1": {ID: "box-1", Name: "Box One", Online: true, Reachable: true},
		},
		caps: map[string][]string{
			"box-1": {nodeproto.TrackSpaces},
		},
	}
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Devices: local,
		Store:   func() assistant.Store { return st },
	})
	lh := captureLarkHost(t, s)

	// Real resolveBotTarget call hits in-process s.devs.Summary("box-1") with zero hub devices.list RPCs.
	rt, err := lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "space-a"})
	if err != nil {
		t.Fatalf("ResolveTarget with online local box-1 while hub bus offline: %v", err)
	}
	if rt.Machine != "box-1" {
		t.Fatalf("resolved machine = %q, want box-1", rt.Machine)
	}
	if got := hub.reads.Load(); got != 0 {
		t.Fatalf("hub devices.list RPC reads = %d, want 0 when local summary hits", got)
	}

	// When the machine is absent locally and hub bus is offline, ResolveTarget preserves the transient error
	// instead of misreporting ErrNoAssistantMachine.
	local.mu.Lock()
	delete(local.summaries, "box-1")
	local.mu.Unlock()
	_, err = lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "space-a"})
	if !errors.Is(err, botcard.ErrDeviceInventoryUnavailable) || errors.Is(err, botcard.ErrNoAssistantMachine) {
		t.Fatalf("ResolveTarget when absent locally and hub offline = %v, want ErrDeviceInventoryUnavailable", err)
	}
	if got := hub.reads.Load(); got == 0 {
		t.Fatal("expected hub devices.list fallback RPC when machine is absent locally")
	}
}

func TestResolveBotTargetPreservesPrimaryMachineAndSpacePolicy(t *testing.T) {
	st := &trackRegistryStore{
		MemStore: &platformtest.MemStore{},
		kinds: []db.TrackKind{
			{Slug: "space", Title: "Space", Config: json.RawMessage(validSpaceKindConfigJSON), Revision: 1},
		},
		tracks: []db.Track{
			{Slug: "space-a", Kind: "space", Title: "Space A", Template: "space", DirName: "tracks/space-a"},
		},
	}
	if err := st.PutSetting(t.Context(), settings.ProfileKey, map[string]any{
		"machine_id":        "box-1",
		"main_machine_id":   "box-2",
		"machine_fallbacks": []string{"box-no-space", "box-2"},
	}); err != nil {
		t.Fatal(err)
	}
	hub := &offlineDeviceHub{
		hello: assistant.Hello{
			Assistant: assistantwire.Placement{Machines: []string{"box-1", "box-no-space", "box-2"}},
		},
	}
	offline := bus.ErrOffline
	hub.deviceErr.Store(&offline)
	local := &localSummaryDevices{
		Devices: devices.New(devices.Options{}),
		summaries: map[string]devices.Summary{
			"box-1":        {ID: "box-1", Name: "Box One", Online: false, Reachable: false},
			"box-no-space": {ID: "box-no-space", Name: "Box No Space", Online: true, Reachable: true},
			"box-2":        {ID: "box-2", Name: "Box Two", Online: true, Reachable: true},
		},
		caps: map[string][]string{
			"box-2": {nodeproto.TrackSpaces},
		},
	}
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Devices: local,
		Store:   func() assistant.Store { return st },
	})
	lh := captureLarkHost(t, s)

	// 1. Without a recorded outage, an ordinary registered space stays on the primary.
	rt, err := lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "space-a"})
	if err != nil || rt.Machine != "box-1" {
		t.Fatalf("ordinary space = (%+v, %v), want settings.MachineID box-1", rt, err)
	}

	// 2. Sensitive built-in health space stays pinned to settings.MachineID.
	rt, err = lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: assistant.SpaceHealth})
	if err != nil || rt.Machine != "box-1" {
		t.Fatalf("health space = (%+v, %v), want pinned primary box-1", rt, err)
	}

	// 3. Unknown unregistered space slug stays fail-closed with an error.
	rt, err = lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "unknown-space-x"})
	if err == nil || rt.Machine == "box-2" {
		t.Fatalf("unknown space = (%+v, %v), want error and no fallback to box-2", rt, err)
	}

	// 4. Explicitly pinned machine never drifts.
	rt, err = lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "space-a", MachineID: "box-1"})
	if err != nil || rt.Machine != "box-1" {
		t.Fatalf("explicitly pinned machine = (%+v, %v), want box-1", rt, err)
	}

	// 5. Existing session keeps settings.MachineID without drifting.
	rt, err = lh.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "space-a", SessionID: "sess-1"})
	if err != nil || rt.Machine != "box-1" {
		t.Fatalf("existing session = (%+v, %v), want box-1", rt, err)
	}
}

type alertCaptureHub struct {
	fleetTurnHub
	mu     sync.Mutex
	pushed []assistantwire.Notification
}

func (h *alertCaptureHub) NotifyRequest(_ context.Context, req assistant.NotifyRequest) (assistant.NotifyResult, error) {
	h.mu.Lock()
	h.pushed = append(h.pushed, req.Notification)
	h.mu.Unlock()
	return assistant.NotifyResult{OK: true}, nil
}

func TestAlertLarkUndeliveredTagsCardSource(t *testing.T) {
	ctx := t.Context()
	st := &trackRegistryStore{MemStore: &platformtest.MemStore{}}
	if err := st.PutSetting(ctx, settings.ProfileKey, map[string]any{"main": "conv1"}); err != nil {
		t.Fatal(err)
	}
	hub := &alertCaptureHub{}
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Devices: devices.New(devices.Options{}),
		Store:   func() assistant.Store { return st },
	})
	lh := captureLarkHost(t, s)
	ah, ok := lh.(interface {
		AlertLarkUndelivered(context.Context, string, string, string, string, string)
	})
	if !ok {
		t.Fatal("larkHost does not implement AlertLarkUndelivered")
	}
	ah.AlertLarkUndelivered(ctx, "oc_1", "om_thread", "om_msg", "work", "not_sent")

	hub.mu.Lock()
	pushed := slices.Clone(hub.pushed)
	hub.mu.Unlock()
	if len(pushed) != 1 || pushed[0].SessionID != "conv1" || pushed[0].GateClass != assistantwire.PushGateSubscribed {
		t.Fatalf("pushed = %+v, want 1 subscribed push to conv1", pushed)
	}

	var days map[string][]struct {
		Source   string `json:"source"`
		Category int    `json:"category"`
		N        int    `json:"n"`
	}
	ok, err := st.Setting(ctx, "assistant.card_ledger", &days)
	if err != nil || !ok {
		t.Fatalf("Setting(assistant.card_ledger) = (ok=%v, err=%v), want saved ledger", ok, err)
	}
	var found, bugs int
	for _, rows := range days {
		for _, r := range rows {
			if r.Category == 0 {
				bugs += r.N
			}
			if r.Source == "lark_undelivered" && r.Category == 7 {
				found += r.N
			}
		}
	}
	if bugs != 0 || found != 1 {
		t.Fatalf("card ledger = %+v, want bugs=0 and lark_undelivered(cat 7)=1", days)
	}
}
