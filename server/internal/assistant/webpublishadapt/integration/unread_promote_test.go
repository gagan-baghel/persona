package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/proto"
)

type memSettingsStore struct {
	assistant.Store
	mu   sync.Mutex
	vals map[string][]byte
}

func (m *memSettingsStore) Setting(_ context.Context, key string, dst any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.vals[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}

func (m *memSettingsStore) PutSetting(_ context.Context, key string, value any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.vals == nil {
		m.vals = map[string][]byte{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	m.vals[key] = raw
	return nil
}

func (m *memSettingsStore) InsertInteraction(context.Context, proto.Interaction) error { return nil }
func (m *memSettingsStore) FinishInteraction(context.Context, string, string, *proto.Resolution) error {
	return nil
}
func (m *memSettingsStore) FinishInteractionOccurrence(context.Context, proto.Interaction, string, *proto.Resolution) (bool, bool, error) {
	return false, false, nil
}
func (m *memSettingsStore) InteractionOutcome(context.Context, string) (string, *proto.Resolution, error) {
	return "", nil, nil
}
func (m *memSettingsStore) Interactions(context.Context, string, string, int) ([]db.InteractionRecord, error) {
	return nil, nil
}
func (m *memSettingsStore) AllowAlways(context.Context, string, string, []string) error { return nil }
func (m *memSettingsStore) AlwaysAllowed(context.Context, string, []string) (bool, error) {
	return false, nil
}
func (m *memSettingsStore) SeenTimes(context.Context) (map[[2]string]time.Time, error) {
	return map[[2]string]time.Time{}, nil
}

func (m *memSettingsStore) MarkSeen(context.Context, string, string, time.Time) error { return nil }

func (m *memSettingsStore) SessionEngagements(context.Context) (map[[2]string]db.SessionEngagement, error) {
	return map[[2]string]db.SessionEngagement{}, nil
}

func (m *memSettingsStore) RecordSessionOpened(context.Context, string, string, time.Time, float64) error {
	return nil
}

func (m *memSettingsStore) RecordSessionUserMessage(context.Context, string, string, time.Time) error {
	return nil
}

type promoteTestHub struct {
	desktopDiscoveryHub
}

func (promoteTestHub) Broadcast(context.Context, assistantwire.Broadcast) {}
func (promoteTestHub) Report(context.Context, assistant.Snapshot) error   { return nil }
func (promoteTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

type promoteTestDevices struct {
	desktopDiscoveryDevices
}

func (d *promoteTestDevices) ConnectedAt(string) time.Time { return time.Time{} }
func (d *promoteTestDevices) Usage() assistantwire.UsageSummary {
	return assistantwire.UsageSummary{}
}
func (d *promoteTestDevices) SetAttention(link.Attention) {}

func (d *promoteTestDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	list, ok := d.Sessions(id)
	if !ok {
		return dst, false
	}
	return append(dst, list...), true
}

func (d *promoteTestDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	list, ok := d.Sessions(id)
	if !ok {
		return nil, false
	}
	var out []proto.Session
	for i := range list {
		if keep(&list[i]) {
			out = append(out, list[i])
		}
	}
	return out, true
}

func TestUserSpokeAutoPromotesFoldedSessionWhileQuietRulesEnabled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	const machine, sid = "desk-mac", "folded-task-run"
	st := &memSettingsStore{}
	devs := &promoteTestDevices{
		desktopDiscoveryDevices: desktopDiscoveryDevices{
			machine: machine,
			sessions: []proto.Session{
				{
					MachineID: machine,
					SessionID: sid,
					Title:     "/cmd · daily report",
					Origin:    "task",
					State:     proto.StateUnread,
					Status:    proto.StatusDone,
					UpdatedAt: time.Now().UTC(),
					LastText:  "All checks completed cleanly.",
				},
			},
		},
	}
	s := assistant.New(assistant.Options{
		Hub:     promoteTestHub{},
		Devices: devs,
		Store:   func() assistant.Store { return st },
	})
	t.Cleanup(s.Close)
	t.Cleanup(cancel)
	s.FleetUp(ctx)

	// Enable quiet rules via PUT /api/v1/agents/display-settings so UnreadQuietPolicy().Any() is true
	// and UnreadChanged(true) publishes the list, folding folded-task-run.
	req := httptest.NewRequest("PUT", "/api/v1/agents/display-settings", strings.NewReader(`{"unread_quiet_prefixes":["/cmd ·"]}`))
	req.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT display-settings = %d %s", w.Code, w.Body.String())
	}

	// Trigger UserSpoke (owner reply in Persona): must NOT be short-circuited by UnreadQuietPolicy().Any().
	s.UserSpoke(ctx, assistant.SessionRef{MachineID: machine, SessionID: sid})

	var promoted map[string]struct {
		MachineID string `json:"machine_id"`
		SessionID string `json:"session_id"`
	}
	ok, err := st.Setting(ctx, "agents.unread_promoted", &promoted)
	if err != nil || !ok || len(promoted) == 0 {
		t.Fatalf("expected UserSpoke to persist auto-promotion while quiet rules active: ok=%v err=%v promoted=%+v", ok, err, promoted)
	}
	found := false
	for _, entry := range promoted {
		if entry.MachineID == machine && entry.SessionID == sid {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("auto-promotion missing %s/%s: %+v", machine, sid, promoted)
	}

	// Delayed Turn-1 EventSeen receipt carrying observed_at strictly older than the live turn's UpdatedAt
	// MUST be ignored without clearing the Turn-2 auto-promotion.
	staleAt := devs.sessions[0].UpdatedAt.Add(-time.Minute).UTC()
	stalePayload, _ := json.Marshal(assistantwire.FleetSeen{
		MachineID:  machine,
		SessionID:  sid,
		ObservedAt: staleAt,
	})
	if !s.FleetEvent(ctx, assistantwire.EventSeen, stalePayload) {
		t.Fatal("FleetEvent(EventSeen) was not handled")
	}
	promoted = nil
	if ok, err := st.Setting(ctx, "agents.unread_promoted", &promoted); err != nil || !ok || len(promoted) == 0 {
		t.Fatalf("stale Turn-1 EventSeen cleared Turn-2 promotion: ok=%v err=%v promoted=%+v", ok, err, promoted)
	}

	// Current Turn-2 EventSeen receipt carrying observed_at == UpdatedAt is accepted and clears the promotion.
	freshAt := devs.sessions[0].UpdatedAt.UTC()
	freshPayload, _ := json.Marshal(assistantwire.FleetSeen{
		MachineID:  machine,
		SessionID:  sid,
		ObservedAt: freshAt,
	})
	if !s.FleetEvent(ctx, assistantwire.EventSeen, freshPayload) {
		t.Fatal("FleetEvent(EventSeen) fresh was not handled")
	}
	promoted = nil
	if ok, err := st.Setting(ctx, "agents.unread_promoted", &promoted); err != nil || (ok && len(promoted) != 0) {
		t.Fatalf("fresh Turn-2 EventSeen did not clear promotion: ok=%v err=%v promoted=%+v", ok, err, promoted)
	}
}
