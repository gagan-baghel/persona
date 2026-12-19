//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestIntegrationsGAColdSettingsGuardsAndReplay(t *testing.T) {
	_, f, _ := threadsChannelService(t, true)
	st := &memStore{}
	st.SetRaw(settingsKey, []byte(`{"main":"m1","machine_id":"server","integrations_v2":false}`))
	st.SetRaw(channelsKey, []byte(`{"examplechat":{"thread_mode":"per_group_and_topic"}}`))
	st.FailKey(settingsKey, errors.New("temporarily unavailable"))
	s := New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)})
	t.Cleanup(s.stopReceiptRechecks)
	receive := func() error {
		return s.ChannelReceive(t.Context(), ChannelReceive{
			Channel: "examplechat",
			Message: json.RawMessage(`{"id":"retry","text":"continue the group","chat_id":"group","chat_kind":"group","thread":"old-thread"}`),
		})
	}
	err := receive()
	var retry *rpc.Error
	if !errors.As(err, &retry) || retry.Code != CodeTryAgain {
		t.Fatalf("cold receipt = %v, want try_again", err)
	}
	if exists, err := st.HasChannelAdmission(t.Context(), "examplechat", "retry"); err != nil || exists {
		t.Fatalf("cold admission persisted a receipt: %t, %v", exists, err)
	}
	if _, found := st.Raw(channelsStateKey); found {
		t.Fatal("unreadable settings consumed the message ID")
	}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/channels", ""},
		{http.MethodGet, "/api/v1/channels/examplechat", ""},
		{http.MethodPut, "/api/v1/channels/examplechat", `{"thread_idle_hours":8}`},
		{http.MethodDelete, "/api/v1/channels/examplechat/binding", ""},
		{http.MethodPost, "/api/v1/channels/examplechat/test", ""},
		{http.MethodGet, "/api/v1/assistant", ""},
		{http.MethodPut, "/api/v1/assistant", `{"timezone":"UTC"}`},
		{http.MethodPut, "/api/v1/assistant", `{"labs_seen":["integrations_v2"]}`},
		{http.MethodPut, "/api/v1/assistant", `{"labs_seen":[]}`},
	} {
		if w := channelAPIRequest(t, s, req.method, req.path, "full", req.body); w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s %s with unreadable settings = %d %s, want 503", req.method, req.path, req.body, w.Code, w.Body)
		}
	}
	if w := channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/examplechat", "answer", `{}`); w.Code != http.StatusForbidden {
		t.Errorf("read-only write with cold settings = %d, want 403", w.Code)
	}
	if len(s.textChannels(t.Context())) != 0 {
		t.Error("cold settings allowed proactive IM")
	}
	if list, err := s.channelsFresh(t.Context()); err != nil || len(list.Channels) != 1 {
		t.Fatalf("cold profile blocked transport reads: %+v %v", list, err)
	}
	st.FailKey(settingsKey, nil)
	if err := receive(); err != nil {
		t.Fatal(err)
	}
	waitAdmissionDrained(t, s)
	if f.sent() != 1 || boundThread(s, channelGroupRouteKey("group")) == "" || lastSendOnceSession(f) != "" {
		t.Fatalf("replay missed the saved group routing: starts=%d last continuation=%q", f.sent(), lastSendOnceSession(f))
	}
	assertIntegrationsGAProfile(t, s)
	s.prefs.profile.Expire()
	st.FailKey(settingsKey, errors.New("temporarily unavailable again"))
	assertIntegrationsGAProfile(t, s)
	if d := getChannelDetail(t, s, "examplechat"); d.ThreadMode != channel.ThreadModePerGroupAndTopic || len(s.textChannels(t.Context())) != 1 {
		t.Fatalf("read failure with a last-good profile hid the channel: %+v", d)
	}
}

func TestQueuedChannelDeliveryKeepsRouteAndTTLWhenProfileIsCold(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	st := s.store().(*memStore)
	const path = "/api/v1/channels/examplechat"
	channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, path, "full", `{"thread_idle_hours":2}`))
	registerAssistantSession(f, "bound-topic")
	if !s.seedThreadBinding("examplechat", "opaque-topic", "server", "bound-topic") {
		t.Fatal("could not seed a settled binding")
	}
	msg := channel.Message{ID: "in-flight", Text: "Continue the topic.", Thread: "opaque-topic"}
	accepted, err := s.admitChannelMessage(t.Context(), "examplechat", msg, "")
	if err != nil || accepted == nil {
		t.Fatalf("admission: %v", err)
	}
	channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, path, "full", `{"thread_mode":"channel_default","thread_idle_hours":1}`))
	st.FailKey(settingsKey, errors.New("temporarily unavailable"))
	restarted := New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)})
	t.Cleanup(restarted.stopReceiptRechecks)
	now := time.Now().Add(90 * time.Minute)
	restarted.setChannelTestClock(func() time.Time { return now })
	restarted.recoverChannelAdmissions(t.Context())
	waitAdmissionDrained(t, restarted)
	row := channelReceipt(t, st, accepted.seq)
	if got := lastSendOnceSession(f); got != "bound-topic" || row.State != assistantwire.ChannelDelivered || row.IdleTTL != 2*time.Hour {
		t.Fatalf("queued receipt %q went to %q with TTL %v", row.State, got, row.IdleTTL)
	}
}

func TestUnconfiguredChannelKeepsLegacyGroupRouting(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	ctx := t.Context()
	const key = "legacy-group-thread"
	s.seedThreadBinding("examplechat", key, "server", "existing")
	registerAssistantSession(f, "existing")
	receive := func(id, text string) {
		t.Helper()
		m := channel.Message{ID: id, Text: text, ChatID: "group", ChatKind: channel.ChatKindGroup, Thread: key}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ChannelReceive(ctx, ChannelReceive{Channel: "examplechat", Message: raw}); err != nil {
			t.Fatal(err)
		}
		waitAdmissionDrained(t, s)
	}
	assertIntegrationsGAProfile(t, s)
	receive("continue", "continue the group")
	if got := lastSendOnceSession(f); got != "existing" {
		t.Fatalf("group delivered to %q, want existing", got)
	}
	receive("reset", "/new")
	if boundThread(s, key) != "" {
		t.Fatal("group /new left its legacy thread bound")
	}
	receive("fresh", "start a fresh group conversation")
	fresh := boundThread(s, key)
	if fresh == "" || fresh == "existing" || f.sent() != 1 {
		t.Fatalf("group after /new: binding=%q starts=%d", fresh, f.sent())
	}
	if rt, err := s.channelTarget(ctx, "examplechat"); err != nil || !rt.main || rt.session.SessionID != "m1" {
		t.Fatalf("group /new moved the default target: %+v, %v", rt, err)
	}
	registerAssistantSession(f, fresh)
	s = newServiceOn(t, f, s.store())
	receive("after-restart", "continue after restart")
	if got := lastSendOnceSession(f); got != fresh {
		t.Fatalf("group delivered to %q after restart, want %q", got, fresh)
	}
}

func TestChannelRoutingDefaultsAcrossManagers(t *testing.T) {
	// Both managers see the same channel ID and capability but own separate settings and bindings.
	newManager := func(id string) (*Service, *fakeHub, *memStore) {
		_, f, _ := threadsChannelService(t, true)
		st := &memStore{}
		return withSettings(t, f, New(Options{ID: id, Hub: f, Store: func() Store { return st }, Logf: testLogf(t)})), f, st
	}
	a, hubA, storeA := newManager("assistant-a")
	b, _, _ := newManager("assistant-b")
	check := func(s *Service, mode channel.ThreadMode, override, key string, idle int) {
		t.Helper()
		assertIntegrationsGAProfile(t, s)
		list := getChannelListByID(t, s)["examplechat"]
		d := getChannelDetail(t, s, "examplechat")
		if list.ThreadMode != mode || d.ThreadMode != mode || d.ThreadIdleHours != idle {
			t.Fatalf("%s: list mode %q, detail mode %q, idle %d", s.id, list.ThreadMode, d.ThreadMode, d.ThreadIdleHours)
		}
		if override == "" && d.TargetOverride != nil || override != "" && (d.TargetOverride == nil || d.TargetOverride.Mode != override) {
			t.Fatalf("%s: target override %+v, want %q", s.id, d.TargetOverride, override)
		}
		msg := channel.Message{Thread: "legacy", ChatID: "chat", TopicID: "topic"}
		binding, _, err := s.threadBindingForTest(context.Background(), "examplechat", msg)
		if err != nil || binding.isThread() != (key != "") || binding.topic != s.storedThreadBindingForTest("examplechat", key).topic {
			t.Fatalf("%s: route %q, want identity for %q, err=%v", s.id, binding.topic, key, err)
		}
	}
	topic := channelTopicRouteKey("chat", "topic")
	seedIntegrationsV2Preference(t, a, false)
	check(a, channel.ThreadModePerTopic, channel.TargetOverrideThreads, topic, 0)
	check(b, channel.ThreadModePerTopic, channel.TargetOverrideThreads, topic, 0)
	rec := channelAPIRequest(t, a, http.MethodPut, "/api/v1/channels/examplechat", "full", `{"thread_mode":"channel_default","thread_idle_hours":7}`)
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body.String())
	}
	a = New(Options{ID: a.id, Hub: hubA, Store: func() Store { return storeA }, Logf: testLogf(t)})
	check(a, channel.ThreadModeChannelDefault, "", "", 7)
	check(b, channel.ThreadModePerTopic, channel.TargetOverrideThreads, topic, 0)
}

func TestChannelRoutingPUTRequiresReadablePrefs(t *testing.T) {
	_, f, _ := threadsChannelService(t, true)
	st := &memStore{}
	st.SetRaw(channelsKey, []byte(`{"examplechat":{"thread_mode":"per_topic"}}`))
	st.FailKey(channelsKey, errors.New("temporarily unavailable"))
	s := newServiceOn(t, f, st)
	put := func() int {
		return channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/examplechat", "full", `{"thread_idle_hours":8}`).Code
	}
	if got := put(); got != http.StatusServiceUnavailable {
		t.Fatalf("PUT with unreadable prefs: %d", got)
	}
	st.FailKey(channelsKey, nil)
	if got := put(); got != http.StatusOK {
		t.Fatalf("retry: %d", got)
	}
	if d := getChannelDetail(t, newServiceOn(t, f, st), "examplechat"); d.ThreadIdleHours != 8 || d.ThreadMode != channel.ThreadModePerTopic {
		t.Fatalf("reloaded: %+v", d.View)
	}
}

func TestMentionChannelRoutingAndIdleHoursHTTP(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{{ID: "mention", Kind: channel.KindMention, Source: channel.SourcePlugin, Installed: true, Capabilities: channel.Capabilities{Threads: true}}}}, nil
	})
	if d := getChannelDetail(t, s, "mention"); d.ThreadMode != channel.ThreadModePerTopic || d.Target == nil || d.Target.Kind != channel.TargetNew {
		t.Fatal(d.View)
	}
	for _, tc := range []struct {
		value string
		code  int
	}{{"87600", 200}, {"87601", 400}, {"1.5", 400}, {"null", 200}} {
		rec := channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/mention", "full", fmt.Sprintf(`{"thread_idle_hours":%s}`, tc.value))
		if rec.Code != tc.code {
			t.Fatalf("PUT %s: %d %s", tc.value, rec.Code, rec.Body.String())
		}
		if d := getChannelDetail(t, s, "mention"); d.ThreadIdleHours != channel.MaxThreadIdleHours || d.ThreadMode != channel.ThreadModePerTopic {
			t.Fatalf("after PUT %s: %+v", tc.value, d.View)
		}
	}
	if err := s.ChannelReceive(context.Background(), ChannelReceive{Channel: "mention", Message: json.RawMessage(`{"id":"mention-1","owner":true,"text":"hello","chat_id":"chat","topic_id":"topic"}`)}); err != nil {
		t.Fatal(err)
	}
	waitAdmissionDrained(t, s)
	if got := boundThreadFor(s, "mention", channelTopicRouteKey("chat", "topic")); got == "" {
		t.Fatal("owner mention did not start a topic conversation")
	}
}

func TestFeishuTopicRoutingAcrossSavedIntegrationsPreferences(t *testing.T) {
	needsLarkLayer(t)
	e := newThreadEnv(t, nil)
	// The extension manager supplies this override for an opted-in topic chat.
	e.f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{
			"channels":         []channel.View{{ID: channel.Feishu, Kind: channel.KindIM, Source: channel.SourceBuiltin, Installed: true}},
			"target_overrides": map[string]*channel.TargetOverride{channel.Feishu: {Mode: channel.TargetOverrideTopics}},
		}, nil
	})
	putTodo(e.s, Todo{ID: "topic-todo", Title: "Topic", Origin: "c1x1x1", Thread: &TodoThread{Channel: channel.Feishu, ChatID: testChat, ThreadID: testThread}})
	for i, on := range []bool{false, true} {
		seedIntegrationsV2Preference(t, e.s, on)
		rec := channelAPIRequest(t, e.s, http.MethodGet, "/api/v1/channels/feishu", "full", "")
		var fields map[string]json.RawMessage
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &fields) != nil || fields["thread_mode"] != nil {
			t.Fatalf("Feishu detail: %d %s", rec.Code, rec.Body.String())
		}
		var ov channel.TargetOverride
		if err := json.Unmarshal(fields["target_override"], &ov); err != nil || ov.Mode != channel.TargetOverrideTopics {
			t.Fatalf("Feishu override: %+v, %v", ov, err)
		}
		rec = channelAPIRequest(t, e.s, http.MethodPut, "/api/v1/channels/feishu", "full", `{"thread_idle_hours":12}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("Feishu PUT: %d", rec.Code)
		}
		raw, err := json.Marshal(topicEvent(fmt.Sprintf("topic-%d", i), "topic reply"))
		if err != nil {
			t.Fatal(err)
		}
		if err := e.s.FeishuMessage(context.Background(), FeishuMessage{Event: raw}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "Feishu topic handoff", func() bool { return len(handoffs(e.f)) == i+1 })
		if got := handoffs(e.f)[i]; got.machine != "server" || got.session != "c1x1x1" {
			t.Fatalf("stored integrations_v2=%t: handed off to %+v", on, got)
		}
	}
}

func TestPerChatAndTopicDeliversEachChatToItsOwnConversation(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	ctx := t.Context()
	rec := channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/examplechat", "full", `{"thread_mode":"per_chat_and_topic"}`)
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if d := getChannelDetail(t, s, "examplechat"); d.ThreadMode != channel.ThreadModePerChatAndTopic ||
		d.TargetOverride == nil || d.TargetOverride.Mode != channel.TargetOverrideChatsAndTopics {
		t.Fatalf("detail mode %q, override %+v", d.ThreadMode, d.TargetOverride)
	}
	// The first message of each chat or topic starts a conversation of its own and binds that chat's route key.
	first := func(m channel.Message, key string) string {
		t.Helper()
		starts := f.sent()
		if err := s.channelForward(ctx, "examplechat", m); err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		bound := boundThread(s, key)
		if f.sent() != starts+1 || bound == "" || bound == "m1" {
			t.Fatalf("%s: %d starts (was %d), bound to %q, want a new conversation", m.ID, f.sent(), starts, bound)
		}
		registerAssistantSession(f, bound)
		return bound
	}
	dmA := first(channel.Message{ID: "a1", Text: "first in A", ChatID: "dm-a", ChatKind: channel.ChatKindDirect, Thread: "dm-a:a1"}, channelDirectRouteKey("dm-a"))
	dmB := first(channel.Message{ID: "b1", Text: "first in B", ChatID: "dm-b", ChatKind: channel.ChatKindDirect, Thread: "dm-b:b1"}, channelDirectRouteKey("dm-b"))
	group := first(channel.Message{ID: "g1", Text: "in the group", ChatID: "group", ChatKind: channel.ChatKindGroup, Thread: "group:g1"}, channelGroupRouteKey("group"))
	topic := first(channel.Message{ID: "t1", Text: "in a topic", ChatID: "dm-a", ChatKind: channel.ChatKindDirect, TopicID: "root", Thread: "dm-a:root"}, channelTopicRouteKey("dm-a", "root"))
	seen := map[string]bool{}
	for _, session := range []string{dmA, dmB, group, topic} {
		if seen[session] {
			t.Fatalf("two chats share conversation %q: %v", session, []string{dmA, dmB, group, topic})
		}
		seen[session] = true
	}
	// A later message in the same chat goes to that chat's conversation, whatever the plugin's own thread says.
	again := func(m channel.Message, want string) {
		t.Helper()
		starts := f.sent()
		if err := s.channelForward(ctx, "examplechat", m); err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if f.sent() != starts || lastSendOnceSession(f) != want {
			t.Fatalf("%s: %d starts (was %d), sent to %q, want %q", m.ID, f.sent(), starts, lastSendOnceSession(f), want)
		}
	}
	again(channel.Message{ID: "a2", Text: "again in A", ChatID: "dm-a", ChatKind: channel.ChatKindDirect, Thread: "dm-a:a2"}, dmA)
	again(channel.Message{ID: "g2", Text: "again in the group", ChatID: "group", ChatKind: channel.ChatKindGroup, Thread: "group:g2"}, group)
	again(channel.Message{ID: "t2", Text: "again in the topic", ChatID: "dm-a", ChatKind: channel.ChatKindDirect, TopicID: "root", Thread: "dm-a:root"}, topic)
	if rt, err := s.channelTarget(ctx, "examplechat"); err != nil || !rt.main || rt.session.SessionID != "m1" {
		t.Fatalf("per-chat routing moved the default target: %+v, %v", rt, err)
	}
}
