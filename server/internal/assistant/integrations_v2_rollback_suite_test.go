package assistant

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The pre-topic manager decodes and re-encodes this shape when it edits a channel.
// Exercise that storage boundary, including the receipt left by the previous process.
func TestChannelStorageAcrossLegacyWrite(t *testing.T) {
	store := openChannelDB(t, newMigratedDatabase(t, db.ManagerSet))
	s, f, node := admissionChannelService(t, true, store)
	close(node.release)
	ctx := t.Context()
	const id = "examplechat"
	const path = "/api/v1/channels/" + id
	channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, path, "full",
		`{"thread_mode":"per_topic","thread_idle_hours":2}`))

	msg := testDualThreadMessage()
	msg.ID, msg.Text = "settled", "Open the topic."
	receiveDBAdmission(t, s, msg)
	waitAdmissionDrained(t, s)
	old := s.storedThreadBindingForTest(id, testTopicThreadKey)
	session := boundThread(s, testTopicThreadKey)
	if session == "" || boundThread(s, testLegacyThreadKey) != session || f.sent() != 1 {
		t.Fatalf("dual keys did not settle on one conversation: %q", session)
	}

	msg.ID, msg.Text = "pending", "Queue a follow-up."
	pending, err := s.admitChannelMessage(ctx, id, msg, "")
	if err != nil || pending == nil {
		t.Fatalf("queue follow-up: %v", err)
	}
	if row := channelReceipt(t, store, pending.seq); row.State != assistantwire.ChannelAccepted || row.IdleTTL != 2*time.Hour {
		t.Fatalf("queued receipt = %q with TTL %s", row.State, row.IdleTTL)
	}
	if ref, _, err := s.threadBindingForTest(ctx, id, channel.Message{Thread: "unbound"}); err != nil || !ref.isThread() {
		t.Fatalf("reserve unbound route: %+v, %v", ref, err)
	}

	type legacyPrefs struct {
		ThreadMode      channel.ThreadMode        `json:"thread_mode,omitempty"`
		ThreadIdleHours int                       `json:"thread_idle_hours,omitempty"`
		Threads         map[string]*channelThread `json:"threads,omitempty"`
	}
	var prefs map[string]legacyPrefs
	if ok, err := store.Setting(ctx, channelsKey, &prefs); !ok || err != nil {
		t.Fatalf("legacy read: found=%t, err=%v", ok, err)
	}
	legacy := prefs[id]
	if legacy.ThreadMode != channel.ThreadModePerTopic || legacy.ThreadIdleHours != 2 || len(legacy.Threads) != 2 {
		t.Fatalf("legacy settings = %+v, want only the two settled alias rows", legacy)
	}
	for _, key := range []string{testTopicThreadKey, testLegacyThreadKey} {
		if row := legacy.Threads[key]; row == nil || string(row.SessionID) != session || row.MachineID != "server" {
			t.Fatalf("legacy alias %q = %+v, want server/%s", key, row, session)
		}
	}
	legacy.ThreadIdleHours = 8
	prefs[id] = legacy
	if err := store.PutSetting(ctx, channelsKey, prefs); err != nil {
		t.Fatalf("legacy write: %v", err)
	}

	reloaded := newServiceOn(t, f, store)
	if detail := getChannelDetail(t, reloaded, id); detail.ThreadMode != channel.ThreadModePerTopic || detail.ThreadIdleHours != 8 ||
		detail.TargetOverride == nil || detail.TargetOverride.Mode != channel.TargetOverrideTopics {
		t.Fatalf("roll-forward settings = %+v", detail)
	}
	topic := reloaded.storedThreadBindingForTest(id, testTopicThreadKey)
	alias := reloaded.storedThreadBindingForTest(id, testLegacyThreadKey)
	if !topic.isThread() || topic.topic != alias.topic || topic.topic == old.topic || reloaded.storedThreadBindingForTest(id, "unbound").isThread() {
		t.Fatal("roll-forward did not reconstruct only the settled aliases with a fresh identity")
	}
	reloaded.recoverChannelAdmissions(ctx)
	waitAdmissionDrained(t, reloaded)
	if row := channelReceipt(t, store, pending.seq); row.State != assistantwire.ChannelFailed || lastSendOnceSession(f) != "" {
		t.Fatalf("receipt whose topic identity was replaced = %q, sent to %q", row.State, lastSendOnceSession(f))
	}
	msg.ID, msg.Thread = "after-roll-forward", ""
	receiveDBAdmission(t, reloaded, msg)
	waitAdmissionDrained(t, reloaded)
	if f.sent() != 1 || lastSendOnceSession(f) != session {
		t.Fatalf("roll-forward started %d chats, continued %q, want the settled chat %q", f.sent(), lastSendOnceSession(f), session)
	}
}

func getChannelDetail(t *testing.T, s *Service, id string) channel.Detail {
	t.Helper()
	rec := channelAPIRequest(t, s, http.MethodGet, "/api/v1/channels/"+id, "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/channels/%s: code=%d body=%s", id, rec.Code, rec.Body.String())
	}
	var d channel.Detail
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("decode GET /api/v1/channels/%s: %v", id, err)
	}
	return d
}

func getChannelListByID(t *testing.T, s *Service) map[string]channel.View {
	t.Helper()
	rec := channelAPIRequest(t, s, http.MethodGet, "/api/v1/channels", "full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/channels: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Channels []channel.View `json:"channels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode GET /api/v1/channels: %v", err)
	}
	byID := make(map[string]channel.View, len(resp.Channels))
	for _, ch := range resp.Channels {
		byID[ch.ID] = ch
	}
	return byID
}

func boundThreadFor(s *Service, channelID, key string) string {
	if t := s.lookupThreadBinding(s.storedThreadBindingForTest(channelID, key)); t != nil {
		return string(t.SessionID)
	}
	return ""
}

func registerAssistantSession(f *fakeHub, sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.sessions["server"] {
		if existing.SessionID == sessionID {
			return
		}
	}
	f.sessions["server"] = append(f.sessions["server"], proto.Session{
		SessionID: sessionID,
		MachineID: "server",
		Assistant: true,
	})
}

func featureValue(features []channel.Feature, id string) (bool, bool) {
	for _, f := range features {
		if f.ID == id {
			return f.On, true
		}
	}
	return false, false
}
