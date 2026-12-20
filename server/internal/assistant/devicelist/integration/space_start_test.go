package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/noderecovery"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

type spaceNodes struct {
	*localSummaryDevices
	checks []string
}

func (n *spaceNodes) Canonical(id string) string {
	switch id {
	case "primary-alias":
		return "primary"
	case "bad-alias":
		return "bad"
	}
	return id
}

func (n *spaceNodes) CallNode(_ context.Context, id, method string, raw json.RawMessage) (json.RawMessage, error) {
	if method != "assistant.segment.check" {
		return json.RawMessage(`{}`), nil
	}
	var p struct{ Launcher string }
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.checks = append(n.checks, id+"/"+p.Launcher)
	if id == "bad" || p.Launcher == "unsupported" {
		return json.RawMessage(`{"registered":true,"prepare":true,"engine":"claude","supervision_policy":false}`), nil
	}
	return json.RawMessage(`{"registered":true,"prepare":true,"engine":"claude","supervision_policy":true}`), nil
}

type spaceHub struct {
	offlineDeviceHub
	mu    sync.Mutex
	calls []string
}

func (h *spaceHub) DeviceCall(ctx context.Context, c assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch c.Method {
	case assistant.DeviceDevicesList:
		return json.RawMessage(`{"devices":[{"id":"primary","online":false,"reachable":false},{"id":"backup","online":true,"reachable":true}]}`), nil
	case assistant.DeviceAssistantPrepare:
		h.calls = append(h.calls, "prepare/"+c.Device)
		if c.Device == "primary" {
			return nil, errors.New("offline")
		}
		return json.RawMessage(`{"cwd":"/tracks/research"}`), nil
	case assistant.DeviceAssistantSend:
		var p struct{ Launcher string }
		if err := json.Unmarshal(c.Params, &p); err != nil {
			return nil, err
		}
		h.calls = append(h.calls, "send/"+c.Device+"/"+p.Launcher)
		return json.RawMessage(`{"session_id":"topic-session"}`), nil
	}
	return h.offlineDeviceHub.DeviceCall(ctx, c)
}

type topicBinding struct {
	larkhost.None
	target assistantwire.ChatTarget
}

func (b *topicBinding) RememberTopicSession(_ context.Context, chat, thread string, t assistantwire.ChatTarget, _ string) {
	if chat == "group" && thread == "topic" {
		b.target = t
	}
}

type spaceFixture struct {
	host    larkhost.Host
	hub     *spaceHub
	nodes   *spaceNodes
	binding *topicBinding
}

func newSpaceFixture(t *testing.T, backups []string, offlineFor time.Duration) *spaceFixture {
	t.Helper()
	ctx := t.Context()
	now := time.Now()
	st := &trackRegistryStore{
		MemStore: &platformtest.MemStore{},
		kinds:    []db.TrackKind{{Slug: "space", Title: "Space", Config: json.RawMessage(validSpaceKindConfigJSON), Revision: 1}},
		tracks: []db.Track{
			{Slug: "research", Kind: "space", Template: "space", Title: "Research"},
			{Slug: "restricted", Kind: "space", Template: "space", DefaultCategories: []string{"health"}},
			{Slug: "archived", Kind: "space", Template: "space", ArchivedAt: &now},
			{Slug: "fixed", Kind: "space", Template: "space", ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"unsupported"}}`)},
		},
	}
	if err := st.PutSetting(ctx, settings.ProfileKey, map[string]any{"machine_id": "primary", "launcher": "claude", "machine_fallbacks": backups, "machine_fallback_minutes": 5}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.LaunchersHealthKey, models.HealthStore{Records: []models.LauncherHealth{{
		Machine: "unhealthy", Launcher: "claude", State: models.HealthFailing, Source: models.HealthSourceCheck, CheckedAt: now,
	}}}); err != nil {
		t.Fatal(err)
	}
	if offlineFor > 0 {
		if err := st.PutSetting(ctx, noderecovery.SettingKey, []map[string]any{{"machine": "primary", "offline_at": now.Add(-offlineFor)}}); err != nil {
			t.Fatal(err)
		}
	}
	h := &spaceHub{}
	n := &spaceNodes{localSummaryDevices: &localSummaryDevices{Devices: devices.New(devices.Options{}), summaries: map[string]devices.Summary{}, caps: map[string][]string{}}}
	for _, id := range []string{"primary", "primary-alias", "legacy", "unhealthy", "bad", "bad-alias", "backup", "other"} {
		h.hello.Assistant.Machines = append(h.hello.Assistant.Machines, id)
		n.summaries[id] = devices.Summary{ID: id, Name: id, Online: id != "primary", Reachable: id != "primary", Home: "/home/test"}
		if id != "legacy" {
			n.caps[id] = []string{nodeproto.TrackSpaces}
		}
	}
	s := assistant.New(assistant.Options{Hub: h, Devices: n, Store: func() assistant.Store { return st }})
	binding := &topicBinding{}
	host := captureLarkHost(t, s, binding)
	if offlineFor > 0 {
		s.NodeDetached("primary")
	}
	return &spaceFixture{host, h, n, binding}
}

func (f *spaceFixture) start(ctx context.Context, r assistantwire.ChatResolved, target assistantwire.ChatTarget, spec *proto.ExecutionSpec) error {
	return f.host.StartRun(ctx, r, target, "message", "first", nil, "", "", map[string]string{"chat": "group", "thread": "topic"}, spec)
}

func TestSpaceBackupDispatch(t *testing.T) {
	f := newSpaceFixture(t, []string{"primary-alias", "missing", "legacy", "unhealthy", "bad", "bad-alias", "backup", "other"}, 10*time.Minute)
	ctx := t.Context()
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"}
	r, err := f.host.ResolveTarget(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.start(ctx, r, target, nil); err != nil || r.Machine != "backup" || !slices.Equal(f.hub.calls, []string{"prepare/backup", "send/backup/claude"}) {
		t.Fatalf("resolved=%q calls=%v error=%v", r.Machine, f.hub.calls, err)
	}
	if !slices.Equal(f.nodes.checks, []string{"bad/claude", "backup/claude", "bad/claude", "backup/claude"}) {
		t.Fatal(f.nodes.checks)
	}
	if b := f.binding.target; b.MachineID != "backup" || b.SessionID != "topic-session" {
		t.Fatalf("binding=%+v", b)
	}
	next, err := f.host.ResolveTarget(ctx, f.binding.target)
	if err != nil || next.IsNew || next.Machine != "backup" || next.Session.SessionID != "topic-session" {
		t.Fatal(next, err)
	}
}

func TestSpaceBackupReconnectedPrimary(t *testing.T) {
	f := newSpaceFixture(t, []string{"backup"}, time.Hour)
	f.nodes.mu.Lock()
	f.nodes.summaries["primary"] = devices.Summary{ID: "primary", Online: true, Reachable: true}
	f.nodes.mu.Unlock()
	r, err := f.host.ResolveTarget(t.Context(), assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"})
	if err != nil || r.Machine != "primary" || len(f.nodes.checks) != 0 {
		t.Fatal(r, err, f.nodes.checks)
	}
}

func TestSpaceBackupBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target assistantwire.ChatTarget
		want   string
	}{
		{"main", assistantwire.ChatTarget{Kind: assistantwire.ChatMain}, "primary"},
		{"empty", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona}, "primary"},
		{"existing", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research", SessionID: "old"}, "primary"},
		{"explicit", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research", MachineID: "other"}, "other"},
		{"pinned offline", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research", MachineID: "primary"}, "primary"},
		{"health", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: assistant.SpaceHealth}, "primary"},
		{"protected", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "restricted"}, "primary"},
		{"unknown", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "unknown"}, ""},
		{"archived", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "archived"}, ""},
		{"fixed launcher", assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "fixed"}, "primary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpaceFixture(t, []string{"backup"}, 10*time.Minute)
			r, err := f.host.ResolveTarget(t.Context(), tc.target)
			if (err != nil) != (tc.want == "") || r.Machine != tc.want {
				t.Fatalf("resolved=%+v err=%v", r, err)
			}
			if tc.want == "other" {
				if err = f.start(t.Context(), r, tc.target, nil); err != nil || f.binding.target.MachineID != "other" {
					t.Fatal(err, f.hub.calls)
				}
			}
			if tc.name == "existing" && r.IsNew {
				t.Fatal("existing session was lost")
			}
			if tc.name == "fixed launcher" && slices.Contains(f.nodes.checks, "backup/claude") {
				t.Fatal("substituted a different launcher")
			}
		})
	}
}

func TestSpaceBackupAfterUpload(t *testing.T) {
	for _, scenario := range []string{"recovered", "capability lost", "not authorized", "not first", "sensitive", "bad model"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSpaceFixture(t, []string{"backup", "other"}, 10*time.Minute)
			target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"}
			r, err := f.host.ResolveTarget(t.Context(), target)
			if err != nil || r.Machine != "backup" {
				t.Fatal(r, err)
			}
			var spec *proto.ExecutionSpec
			f.nodes.mu.Lock()
			switch scenario {
			case "recovered":
				f.nodes.summaries["primary"] = devices.Summary{ID: "primary", Online: true, Reachable: true}
			case "capability lost":
				delete(f.nodes.caps, "backup")
			case "not authorized":
				r.Machine = "outside"
			case "not first":
				r.Machine = "other"
			case "sensitive":
				target.Space = assistant.SpaceHealth
			case "bad model":
				spec = &proto.ExecutionSpec{Runtime: "missing"}
			}
			f.nodes.mu.Unlock()
			if err = f.start(t.Context(), r, target, spec); err == nil || len(f.hub.calls) > 0 || f.binding.target.SessionID != "" {
				t.Fatal(err, f.hub.calls, f.binding.target)
			}
		})
	}
}

func TestSpaceBackupNoEligibleDestination(t *testing.T) {
	for _, tc := range []struct {
		name    string
		backups []string
		age     time.Duration
	}{
		{"disabled", nil, time.Hour},
		{"unknown duration", []string{"backup"}, 0},
		{"brief outage", []string{"backup"}, time.Minute},
		{"exhausted", []string{"legacy", "bad"}, time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpaceFixture(t, tc.backups, tc.age)
			target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"}
			r, err := f.host.ResolveTarget(t.Context(), target)
			if err != nil || r.Machine != "primary" {
				t.Fatal(r, err)
			}
			err = f.start(t.Context(), r, target, nil)
			if err == nil || !slices.Equal(f.hub.calls, []string{"prepare/primary"}) || f.binding.target.SessionID != "" {
				t.Fatal(err, f.hub.calls)
			}
		})
	}
}
