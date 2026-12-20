package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type inboundAlert struct {
	chatID    string
	threadID  string
	messageID string
	space     string
	code      string
}

type inboundTestHost struct {
	*Service
	mu            sync.Mutex
	busConnected  bool
	busReady      chan struct{}
	sleeps        []time.Duration
	alerts        []inboundAlert
	notes         []string
	ensureTodoErr error
	logs          []string
	onLog         func(string)
	startRunHook  func(messageID string) error
	timings       map[string]time.Duration
}

func newInboundTestHost(t *testing.T, hub *fakeHub) (*inboundTestHost, *Layer) {
	t.Helper()
	svc := newTestService(t, hub)
	h := &inboundTestHost{
		Service:      svc,
		busConnected: true,
		busReady:     make(chan struct{}),
	}
	close(h.busReady)
	layer := New(h)
	svc.layer = layer
	return h, layer
}

func (h *inboundTestHost) disconnectBus() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busConnected {
		h.busConnected = false
		h.busReady = make(chan struct{})
	}
}

func (h *inboundTestHost) reconnectBus() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.busConnected {
		h.busConnected = true
		close(h.busReady)
	}
}

func (h *inboundTestHost) HubConnected() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.busConnected
}

func (h *inboundTestHost) WaitHubConnected(ctx context.Context) error {
	h.mu.Lock()
	if h.busConnected {
		h.mu.Unlock()
		return nil
	}
	ch := h.busReady
	h.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *inboundTestHost) InboundSleep(_ context.Context, d time.Duration) error {
	h.mu.Lock()
	h.sleeps = append(h.sleeps, d)
	h.mu.Unlock()
	return nil
}

func (h *inboundTestHost) Timings() (map[string]time.Duration, map[string][]time.Duration) {
	h.mu.Lock()
	one := h.timings
	h.mu.Unlock()
	baseOne, baseLists := h.Service.Timings()
	if len(one) == 0 {
		return baseOne, baseLists
	}
	return one, baseLists
}

func (h *inboundTestHost) StartRun(ctx context.Context, rt assistantwire.ChatResolved, t assistantwire.ChatTarget, messageID, text string, images []proto.Image, probe, reaction string, ext map[string]string, start *proto.ExecutionSpec) error {
	h.mu.Lock()
	hook := h.startRunHook
	h.mu.Unlock()
	if hook != nil {
		if err := hook(messageID); err != nil {
			ch := h.ch()
			h.Service.tmu.Lock()
			ch.started = append(ch.started, startedRun{rt: rt, t: t, start: start, messageID: messageID, text: text, images: images, probe: probe, reaction: reaction, ext: ext})
			h.Service.tmu.Unlock()
			return err
		}
	}
	return h.Service.StartRun(ctx, rt, t, messageID, text, images, probe, reaction, ext, start)
}

func (h *inboundTestHost) AlertLarkUndelivered(_ context.Context, chatID, threadID, messageID, space, code string) {
	h.mu.Lock()
	h.alerts = append(h.alerts, inboundAlert{chatID: chatID, threadID: threadID, messageID: messageID, space: space, code: code})
	h.mu.Unlock()
}

func (h *inboundTestHost) EnsureTodosLoaded(context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ensureTodoErr
}

func (h *inboundTestHost) Note(ctx context.Context, to assistantwire.ChannelTarget, replyTo, text string) {
	h.mu.Lock()
	h.notes = append(h.notes, text)
	h.mu.Unlock()
	h.Service.Note(ctx, to, replyTo, text)
}

func (h *inboundTestHost) Logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	h.mu.Lock()
	h.logs = append(h.logs, line)
	cb := h.onLog
	h.mu.Unlock()
	if cb != nil {
		cb(line)
	}
}

func makeTextMessageRaw(chatType, chatID, threadID, msgID, owner, text string) json.RawMessage {
	content, _ := json.Marshal(map[string]string{"text": text})
	ev := botcard.MessageEvent{}
	ev.Sender.SenderType = "user"
	ev.Sender.SenderID.OpenID = owner
	ev.Message.ChatType = chatType
	ev.Message.ChatID = chatID
	ev.Message.ThreadID = threadID
	ev.Message.MessageID = msgID
	ev.Message.MessageType = "text"
	ev.Message.Content = string(content)
	raw, _ := json.Marshal(ev)
	return raw
}

func setupInboundFeishuHub(owner string, topicSpaces map[string]string) (*fakeHub, *[]map[string]any) {
	hub, posts := feishuHub(owner, time.Unix(100, 0))
	hub.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{
			Ready:       true,
			Enabled:     true,
			Owner:       owner,
			PairedAt:    time.Unix(100, 0),
			PublicURL:   "http://hub.example:18660",
			Chats:       []string{"oc_group_1"},
			TopicSpaces: topicSpaces,
			Features:    FeishuFeatures{Main: true, Agents: true, Cards: true, ReadGroup: true, ReadGroupDirect: true},
		}, nil
	})
	hub.answerApp(AppFeishu, FeishuText, func(p json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(p, &m)
		*posts = append(*posts, m)
		return map[string]any{"message_id": "om_reply"}, nil
	})
	return hub, posts
}

func TestFeishuInboundBusDisconnectQueuesFIFOAndRecovers(t *testing.T) {
	hub, posts := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
	h, layer := newInboundTestHost(t, hub)
	h.ch().main = "conv-main"
	// Warm the bot status cache before disconnecting the hub bus, simulating a live slot switch.
	if _, err := layer.chat().feishuStatus(context.Background()); err != nil {
		t.Fatalf("warm feishuStatus: %v", err)
	}

	h.disconnectBus()
	h.ch().resolve = func(t assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
		if !h.HubConnected() {
			return assistantwire.ChatResolved{}, botcard.ErrDeviceInventoryUnavailable
		}
		return assistantwire.ChatResolved{Machine: "box-1", MachineName: "Box One", Label: "space-a", IsNew: true}, nil
	}

	queuedCh := make(chan struct{})
	var queuedOnce sync.Once
	h.mu.Lock()
	h.onLog = func(line string) {
		if strings.Contains(line, "waiting_on=bus") {
			queuedOnce.Do(func() { close(queuedCh) })
		}
	}
	h.mu.Unlock()

	ids := []string{"om_fifo_1", "om_fifo_2", "om_fifo_3"}
	for _, id := range ids {
		if err := layer.Message(context.Background(), FeishuMessage{
			Event: makeTextMessageRaw("group", "oc_group_1", "omt_topic_1", id, "ou_owner", "hello "+id),
		}); err != nil {
			t.Fatalf("FeishuMessage %s: %v", id, err)
		}
	}

	// Wait until the first worker has logged entering the disconnected bus queue (event-driven, no sleep).
	select {
	case <-queuedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound worker to queue on disconnected bus")
	}

	// Reconnect the hub bus and wait for all queued messages to finish.
	h.reconnectBus()
	if err := layer.Wait(context.Background()); err != nil {
		t.Fatalf("layer.Wait: %v", err)
	}

	ch := h.ch()
	h.Service.tmu.Lock()
	var gotIDs []string
	for _, run := range ch.started {
		gotIDs = append(gotIDs, run.messageID)
	}
	h.Service.tmu.Unlock()

	if !slices.Equal(gotIDs, ids) {
		t.Fatalf("delivered order = %v, want %v", gotIDs, ids)
	}
	if len(*posts) != 0 {
		t.Fatalf("unexpected error replies posted to chat: %+v", *posts)
	}
	h.mu.Lock()
	alerts := len(h.alerts)
	recoveredLogged := slices.ContainsFunc(h.logs, func(line string) bool {
		return strings.Contains(line, "inbound bus recovered after") && strings.Contains(line, "waiting_on=bus")
	})
	h.mu.Unlock()
	if alerts != 0 {
		t.Fatalf("unexpected undelivered alerts: %d", alerts)
	}
	if !recoveredLogged {
		t.Fatalf("expected recovery log entry with waiting_on=bus, got logs: %v", h.logs)
	}
}

func TestFeishuInboundConnectedBusReleasesGateImmediately(t *testing.T) {
	hub, _ := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
	h, layer := newInboundTestHost(t, hub)
	h.timings = map[string]time.Duration{"turn_wait": 20 * time.Millisecond, "bus_ready_wait": 5 * time.Second}

	m1Entered := make(chan struct{})
	m1Release := make(chan struct{})
	m2Done := make(chan struct{})
	h.startRunHook = func(messageID string) error {
		if messageID == "om_slow_1" {
			close(m1Entered)
			<-m1Release
			return nil
		}
		if messageID == "om_fast_2" {
			close(m2Done)
		}
		return nil
	}

	if err := layer.Message(context.Background(), FeishuMessage{
		Event: makeTextMessageRaw("group", "oc_group_1", "omt_conn_1", "om_slow_1", "ou_owner", "slow"),
	}); err != nil {
		t.Fatalf("FeishuMessage 1: %v", err)
	}
	<-m1Entered
	if err := layer.Message(context.Background(), FeishuMessage{
		Event: makeTextMessageRaw("group", "oc_group_1", "omt_conn_1", "om_fast_2", "ou_owner", "fast"),
	}); err != nil {
		t.Fatalf("FeishuMessage 2: %v", err)
	}

	// Because the bus is connected, om_fast_2 must proceed once turn_wait (20ms) elapses without waiting on busGate.
	select {
	case <-m2Done:
	case <-time.After(2 * time.Second):
		close(m1Release)
		t.Fatal("connected bus held om_fast_2 behind om_slow_1 on busGate")
	}
	close(m1Release)
	if err := layer.Wait(context.Background()); err != nil {
		t.Fatalf("layer.Wait: %v", err)
	}
	h.mu.Lock()
	badLog := slices.ContainsFunc(h.logs, func(line string) bool {
		return strings.Contains(line, "inbound bus disconnected")
	})
	h.mu.Unlock()
	if badLog {
		t.Fatalf("unexpected disconnected log when bus was connected: %v", h.logs)
	}
}

func TestFeishuInboundStartRunDoesNotRetryAmbiguousInFlightError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded},
		{name: "connection reset", err: errors.New("read tcp: connection reset by peer")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, _ := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
			h, layer := newInboundTestHost(t, hub)
			h.ch().startErr = tc.err

			if err := layer.Message(context.Background(), FeishuMessage{
				Event: makeTextMessageRaw("group", "oc_group_1", "omt_noretry", "om_noretry_"+tc.name, "ou_owner", "start once"),
			}); err != nil {
				t.Fatalf("FeishuMessage: %v", err)
			}
			if err := layer.Wait(context.Background()); err != nil {
				t.Fatalf("layer.Wait: %v", err)
			}
			ch := h.ch()
			h.Service.tmu.Lock()
			calls := len(ch.started)
			h.Service.tmu.Unlock()
			if calls != 1 {
				t.Fatalf("StartRun attempts for %s = %d, want 1 (must not blind-retry ambiguous in-flight error)", tc.name, calls)
			}
		})
	}

	// Provably not-delivered error (rpc.ErrNotSent) IS retried safely and succeeds on recovery.
	t.Run("not delivered retries safely", func(t *testing.T) {
		hub, posts := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
		h, layer := newInboundTestHost(t, hub)
		attempts := 0
		h.startRunHook = func(string) error {
			attempts++
			if attempts <= 2 {
				return rpc.ErrNotSent
			}
			return nil
		}
		if err := layer.Message(context.Background(), FeishuMessage{
			Event: makeTextMessageRaw("group", "oc_group_1", "omt_safetry", "om_safetry_1", "ou_owner", "retry safely"),
		}); err != nil {
			t.Fatalf("FeishuMessage: %v", err)
		}
		if err := layer.Wait(context.Background()); err != nil {
			t.Fatalf("layer.Wait: %v", err)
		}
		if attempts != 3 || len(*posts) != 0 {
			t.Fatalf("attempts=%d posts=%d, want 3/0", attempts, len(*posts))
		}
	})
}

func TestFeishuInboundTransientRetryRecoversWithoutGroupError(t *testing.T) {
	hub, posts := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
	h, layer := newInboundTestHost(t, hub)
	attempts := 0
	h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
		attempts++
		if attempts <= 3 {
			return assistantwire.ChatResolved{}, fmt.Errorf("devices.list: not connected to the hub: %w", botcard.ErrDeviceInventoryUnavailable)
		}
		return assistantwire.ChatResolved{Machine: "box-1", MachineName: "Box One", Label: "space-a", IsNew: true}, nil
	}

	if err := layer.Message(context.Background(), FeishuMessage{
		Event: makeTextMessageRaw("group", "oc_group_1", "omt_topic_2", "om_retry_1", "ou_owner", "status check"),
	}); err != nil {
		t.Fatalf("FeishuMessage: %v", err)
	}
	if err := layer.Wait(context.Background()); err != nil {
		t.Fatalf("layer.Wait: %v", err)
	}

	if attempts != 4 {
		t.Fatalf("resolve attempts = %d, want 4", attempts)
	}
	wantSleeps := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	h.mu.Lock()
	gotSleeps := slices.Clone(h.sleeps)
	alerts := len(h.alerts)
	h.mu.Unlock()
	if !slices.Equal(gotSleeps, wantSleeps) {
		t.Fatalf("backoff sleeps = %v, want %v", gotSleeps, wantSleeps)
	}
	if len(h.ch().started) != 1 || h.ch().started[0].messageID != "om_retry_1" {
		t.Fatalf("started runs = %+v, want om_retry_1", h.ch().started)
	}
	if len(*posts) != 0 || alerts != 0 {
		t.Fatalf("unexpected group posts (%d) or alerts (%d)", len(*posts), alerts)
	}
}

func TestFeishuInboundFailureNeverLeaksRawErrorAndAlertsOwner(t *testing.T) {
	const secretFragment = "pq: relation internal_secret_table token=leak_999"
	rawErr := errors.New(secretFragment)

	type tc struct {
		name      string
		setup     func(h *inboundTestHost, hub *fakeHub)
		msg       FeishuMessage
		wantSpace string
	}
	cases := []tc{
		{
			name: "p2p feishuMessage",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg: FeishuMessage{Event: makeTextMessageRaw("p2p", "oc_p2p", "", "om_fail_1", "ou_owner", "ping")},
		},
		{
			name: "topic EnsureTodosLoaded",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ensureTodoErr = rawErr
			},
			msg: FeishuMessage{Event: makeTextMessageRaw("group", "oc_group_1", "omt_fail_2", "om_fail_2", "ou_owner", "ping")},
		},
		{
			name: "bound todo topic recorded",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ch().todoOf = func(chat, thread string) (assistantwire.ChatTodo, bool) {
					return assistantwire.ChatTodo{ID: "todo_1", Title: "Demo Task"}, true
				}
				h.ch().decision = func(string, string, string) string { return assistantwire.DecisionNoted }
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg: FeishuMessage{Event: makeTextMessageRaw("group", "oc_group_1", "omt_fail_3", "om_fail_3", "ou_owner", "decision text")},
		},
		{
			name: "bound topic session",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.layer.RememberTopicSession(context.Background(), "oc_group_1", "omt_fail_4", botTarget{Kind: targetPersona, MachineID: "box-1", SessionID: "s1", Space: "space-a"}, "Space A")
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg:       FeishuMessage{Event: makeTextMessageRaw("group", "oc_group_1", "omt_fail_4", "om_fail_4", "ou_owner", "follow up")},
			wantSpace: "space-a",
		},
		{
			name: "space topic group",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg:       FeishuMessage{Event: makeTextMessageRaw("group", "oc_group_1", "omt_fail_5", "om_fail_5", "ou_owner", "space msg")},
			wantSpace: "space-a",
		},
		{
			name: "unbound plain topic",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg: FeishuMessage{Event: makeTextMessageRaw("group", "oc_group_other", "omt_fail_6", "om_fail_6", "ou_owner", "plain msg")},
		},
		{
			name: "group /read",
			setup: func(h *inboundTestHost, _ *fakeHub) {
				h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
					return assistantwire.ChatResolved{}, rawErr
				}
			},
			msg: FeishuMessage{From: FeishuFromRead, Event: makeTextMessageRaw("group", "oc_group_1", "omt_fail_7", "om_fail_7", "ou_owner", "/read summarize")},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hub, posts := setupInboundFeishuHub("ou_owner", map[string]string{"oc_group_1": "space-a"})
			h, layer := newInboundTestHost(t, hub)
			h.ch().hello.Locale = string(i18n.En)
			c.setup(h, hub)

			if err := layer.Message(context.Background(), c.msg); err != nil {
				t.Fatalf("layer.Message: %v", err)
			}
			if err := layer.Wait(context.Background()); err != nil {
				t.Fatalf("layer.Wait: %v", err)
			}

			if len(*posts) == 0 {
				t.Fatal("expected user-facing failure notice in chat")
			}
			rawReply, _ := json.Marshal(*posts)
			if strings.Contains(string(rawReply), secretFragment) || strings.Contains(string(rawReply), "leak_999") {
				t.Fatalf("raw internal error leaked to chat: %s", string(rawReply))
			}

			h.mu.Lock()
			alerts := slices.Clone(h.alerts)
			h.mu.Unlock()
			if len(alerts) != 1 {
				t.Fatalf("undelivered alerts = %+v, want 1", alerts)
			}
			if alerts[0].space != c.wantSpace || alerts[0].code == "" {
				t.Fatalf("alert = %+v, want space=%q and non-empty code", alerts[0], c.wantSpace)
			}
		})
	}
}

func TestFeishuInboundPreservesExplicitBusinessRefusals(t *testing.T) {
	hub, posts := setupInboundFeishuHub("ou_owner", nil)
	h, layer := newInboundTestHost(t, hub)
	h.ch().hello.Locale = string(i18n.En)
	h.ch().resolve = func(assistantwire.ChatTarget) (assistantwire.ChatResolved, error) {
		return assistantwire.ChatResolved{}, botcard.WrapUserError("chat_off", i18n.T(i18n.En, "assistant-feishu.chat_off"))
	}

	if err := layer.Message(context.Background(), FeishuMessage{
		Event: makeTextMessageRaw("p2p", "oc_p2p", "", "om_refuse_1", "ou_owner", "hello"),
	}); err != nil {
		t.Fatalf("layer.Message: %v", err)
	}
	if err := layer.Wait(context.Background()); err != nil {
		t.Fatalf("layer.Wait: %v", err)
	}
	rawReply, _ := json.Marshal(*posts)
	want := i18n.T(i18n.En, "assistant-feishu.chat_off")
	if !strings.Contains(string(rawReply), want) {
		t.Fatalf("expected explicit refusal %q in %s", want, string(rawReply))
	}
	h.mu.Lock()
	alerts := len(h.alerts)
	h.mu.Unlock()
	if alerts != 0 {
		t.Fatalf("explicit business refusal should not alert owner, got %d alerts", alerts)
	}
}
