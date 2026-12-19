//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s *Service) setChannelTestClock(now func() time.Time) {
	s.chans.mu.Lock()
	defer s.chans.mu.Unlock()
	s.chans.now = now
}

func (s *Service) channelCommand(ctx context.Context, id string, m channel.Message, text string) (bool, string) {
	binding, v, err := s.threadBindingForTest(ctx, id, m)
	if err != nil {
		panic(err)
	}
	handled, rest, _ := s.handleChannelCommand(ctx, &binding, m.ID, text, func() channel.View { return v }, nil)
	return handled, rest
}

// A thread's first message starts a conversation of its own and later ones continue it; another thread gets another,
// and a message without a thread still goes to the channel's target, which the threads never move (#11939).
func TestChannelThreadsGetConversationsOfTheirOwn(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	ctx := context.Background()
	forward := func(m channel.Message) {
		t.Helper()
		if err := s.channelForward(ctx, "examplechat", m); err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
	}

	// Raw JSON, as the extension sends it: a host that drops the field would send this to the main chat.
	var m channel.Message
	if err := json.Unmarshal([]byte(`{"id":"om_1","text":"first topic","thread":"chat_a:om_1"}`), &m); err != nil {
		t.Fatal(err)
	}
	forward(m)
	if n := f.sent(); n != 1 {
		t.Fatalf("a thread's first message started %d conversations, want 1", n)
	}
	first := boundThread(s, "chat_a:om_1")
	if first == "" || first == "m1" {
		t.Fatalf("the thread is bound to %q, want a new conversation", first)
	}
	if main := s.settings(ctx).Main; main != "m1" {
		t.Fatalf("a thread's conversation became the main one: %q", main)
	}
	if rt, err := s.channelTarget(ctx, "examplechat"); err != nil || !rt.main || rt.session.SessionID != "m1" {
		t.Fatalf("a thread moved the channel's target: %+v %v", rt, err)
	}

	f.setSessions("server", proto.Session{SessionID: "m1", MachineID: "server", Assistant: true},
		proto.Session{SessionID: first, MachineID: "server", Assistant: true})
	forward(channel.Message{ID: "om_2", Text: "in the first topic again", Thread: "chat_a:om_1"})
	if n := f.sent(); n != 1 || lastSendOnceSession(f) != first {
		t.Fatalf("the thread's next message: %d starts, sent to %q, want its conversation %q", n, lastSendOnceSession(f), first)
	}

	forward(channel.Message{ID: "om_3", Text: "second topic", Thread: "chat_a:om_3"})
	second := boundThread(s, "chat_a:om_3")
	if n := f.sent(); n != 2 || second == "" || second == first {
		t.Fatalf("another thread: %d starts, bound to %q (the first is %q)", n, second, first)
	}

	forward(channel.Message{ID: "om_4", Text: "no thread"})
	if n := f.sent(); n != 2 || lastSendOnceSession(f) != "m1" {
		t.Fatalf("a message without a thread: %d starts, sent to %q, want the main chat", n, lastSendOnceSession(f))
	}
	// om_2 folds into om_1's run (the same conversation, still answering); the other conversations have runs of their own.
	runs := s.channelRuns("examplechat")
	sessions := map[string]bool{}
	for _, r := range runs {
		sessions[r.SessionID] = true
	}
	if len(runs) != 3 || !sessions[first] || !sessions[second] || !sessions["m1"] {
		t.Fatalf("one run per conversation: %+v", runs)
	}
}

func TestChannelReplyCommandRouteNeedsOriginalAnchor(t *testing.T) {
	service, hub, node := admissionChannelService(t, true, nil)
	close(node.release)
	const route = "cmd:shared:group:first"
	for _, id := range []string{"first", "second"} {
		receiveDBAdmission(t, service, channel.Message{ID: id, ChatID: "group", Thread: route, Text: "Start."})
		waitAdmissionDrained(t, service)
	}
	session := boundThread(service, route)
	if _, err := service.toolChannelReply(t.Context(), "server", session, json.RawMessage(`{"text":"Ambiguous"}`)); err == nil {
		t.Fatal("a command route incorrectly established a common topic")
	}
	args := fmt.Appendf(nil, `{"text":"Done","anchor":%q}`, channelroute.AnchorID("examplechat", "first"))
	if _, err := service.toolChannelReply(t.Context(), "server", session, args); err != nil {
		t.Fatal(err)
	}
	if sent := hub.appParams(AppChannels, ChannelsSend); len(sent) != 1 || sent[0]["reply_to"] != "first" {
		t.Fatalf("wrong command reply: %+v", sent)
	}
}

func TestChannelReplyUnbindDuringLookup(t *testing.T) {
	store := &memStore{}
	anchor := assistantwire.ChannelAnchor{Contribution: "examplechat", ReplyTo: "old", Sequence: 1}
	state := channelsState{ChannelAnchor: channelroute.Anchors(nil).With("server", "m1", anchor)}
	if err := store.PutSetting(t.Context(), channelsStateKey, state); err != nil {
		t.Fatal(err)
	}
	service, hub, _ := admissionChannelService(t, true, store)
	service.forgetChannelList()
	hub.answerAppBlocking(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		err := service.ChannelUnbound(t.Context(), ChannelUnbound{Channel: "examplechat"})
		return channelTransportList{Channels: []channel.View{{ID: "examplechat", Kind: channel.KindIM, Source: channel.SourcePlugin}}}, err
	})
	args := fmt.Appendf(nil, `{"text":"Done","anchor":%q}`, channelroute.AnchorID("examplechat", "old"))
	if _, err := service.toolChannelReply(t.Context(), "server", "m1", args); !errors.Is(err, errChannelAdmissionChanged) {
		t.Fatalf("stale reply after unbind: %v", err)
	}
	var restored channelsState
	if _, err := store.Setting(t.Context(), channelsStateKey, &restored); err != nil || len(restored.ChannelAnchor) != 0 || len(hub.appParams(AppChannels, ChannelsSend)) != 0 {
		t.Fatalf("old anchor sent or restored after unbind: %+v, %v", restored, err)
	}
}

func TestChannelReplyUsesLatestConversationAnchor(t *testing.T) {
	store := &memStore{}
	service, hub, node := admissionChannelService(t, true, store)
	close(node.release)
	ctx := t.Context()
	var attempts []channel.SendParams
	hub.answerApp(AppChannels, ChannelsSend, func(raw json.RawMessage) (any, error) {
		var params struct {
			Channel string `json:"channel"`
			channel.SendParams
		}
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		if params.Channel != "examplechat" || params.Kind != channel.OutAnswer || params.Ref == "" {
			return nil, fmt.Errorf("unexpected send: %s", raw)
		}
		attempts = append(attempts, params.SendParams)
		return struct{}{}, nil
	})
	call := func(session, args string, assistant bool) proto.ToolResult {
		t.Helper()
		return service.mcpCall(ctx, "server", session, channelroute.ReplyTool, json.RawMessage(args), assistant)
	}
	if result := call("m1", `{"text":"No channel"}`, true); !result.IsError || !strings.Contains(resultText(result), "channel anchor") {
		t.Fatalf("unanchored tool result: %+v", result)
	}
	checkDiscovery := func(want bool) {
		t.Helper()
		supervise := withToolSet(ctx, json.RawMessage(`{"tool_set":"supervise"}`))
		if toolListed(service.ToolsFor(ctx, "server", "s1"), channelroute.ReplyTool) != want ||
			toolListed(service.sessionMCPTools(ctx, "server", "s1", true, false), channelroute.ReplyTool) != want ||
			toolListed(service.sessionMCPTools(supervise, "server", "s1", true, false), channelroute.ReplyTool) != want {
			t.Fatalf("channel_reply discovery for s1, want %t", want)
		}
	}
	before, _ := service.mcpChanges.Snapshot()
	for _, message := range []channel.Message{
		{ID: "first", ChatID: "group", TopicID: "first", Thread: "topic", Text: "Start the work."},
		{ID: "latest", ChatID: "group", TopicID: "first", Thread: "topic", Text: "Continue the work.", ReplyTo: "quoted-message"},
	} {
		receiveDBAdmission(t, service, message)
		waitAdmissionDrained(t, service)
		session := boundThread(service, message.Thread)
		var saved channelsState
		if _, err := store.Setting(ctx, channelsStateKey, &saved); err != nil {
			t.Fatal(err)
		}
		anchor, found := saved.ChannelAnchor.Lookup("server", session)
		if session != "s1" || !found || anchor.Contribution != "examplechat" || anchor.ReplyTo != message.ID || string(anchor.TopicID) != message.TopicID {
			t.Fatalf("session %q anchor after %q: %+v", session, message.ID, anchor)
		}
	}
	listed, _ := service.mcpChanges.Snapshot()
	checkDiscovery(true)
	if before == listed || toolListed(service.mcpTools(ctx, true), channelroute.ReplyTool) ||
		toolListed(service.sessionMCPTools(ctx, "server", "m1", true, false), channelroute.ReplyTool) ||
		toolListed(service.sessionMCPTools(ctx, "server", "s1", false, false), channelroute.ReplyTool) {
		t.Fatal("channel_reply must appear only in anchored assistant sessions")
	}
	if result := call("s1", `{"text":"Agent attempt"}`, false); !result.IsError {
		t.Fatalf("Agent tool result: %+v", result)
	}
	if result := call("s1", `{"text":"Attempt to retarget","reply_to":"other"}`, true); !result.IsError {
		t.Fatalf("accepted caller-supplied reply_to: %+v", result)
	}
	if len(attempts) != 0 {
		t.Fatalf("denied calls reached the channel: %+v", attempts)
	}
	result := call("s1", `{"text":"Final result"}`, true)
	if result.IsError || len(attempts) != 1 || attempts[0].ReplyTo != "latest" || attempts[0].Text != "Final result" {
		t.Fatalf("reply to latest message: %+v, sends: %+v", result, attempts)
	}
	if err := service.ChannelUnbound(ctx, ChannelUnbound{Channel: "examplechat"}); err != nil {
		t.Fatal(err)
	}
	checkDiscovery(false)
	if after, _ := service.mcpChanges.Snapshot(); after == listed {
		t.Fatal("unbinding the last channel did not refresh tool discovery")
	}
	if result := call("s1", `{"text":"After unbind"}`, true); !result.IsError || len(attempts) != 1 {
		t.Fatalf("unbound anchor still sends: %+v", result)
	}
}

// Without capabilities.threads the key means nothing: the message goes to the channel's target as before.
func TestChannelThreadIgnoredWithoutCapability(t *testing.T) {
	s, f, _ := threadsChannelService(t, false)
	if err := s.channelForward(context.Background(), "examplechat", channel.Message{ID: "om_1", Text: "hi", Thread: "chat_a:om_1"}); err != nil {
		t.Fatal(err)
	}
	if n := f.sent(); n != 0 || lastSendOnceSession(f) != "m1" || boundThread(s, "chat_a:om_1") != "" {
		t.Fatalf("%d starts, sent to %q, bound %q: want the main chat and no binding", n, lastSendOnceSession(f), boundThread(s, "chat_a:om_1"))
	}
}

// A thread whose conversation is gone starts a new one and is bound to it.
func TestChannelThreadWhoseConversationIsGoneStartsAnew(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	s.seedThreadBinding("examplechat", "chat_a:om_1", "server", "deleted")
	if err := s.channelForward(context.Background(), "examplechat", channel.Message{ID: "om_2", Text: "hi", Thread: "chat_a:om_1"}); err != nil {
		t.Fatal(err)
	}
	if got := boundThread(s, "chat_a:om_1"); f.sent() != 1 || got == "" || got == "deleted" {
		t.Fatalf("%d starts, bound to %q: want a new conversation", f.sent(), got)
	}
}

// A thread whose conversation can't be looked up now (its computer doesn't answer) is an error, not a new conversation:
// the thread keeps its history for when the computer is back.
func TestChannelThreadUnreachableKeepsItsConversation(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	s.seedThreadBinding("examplechat", "chat_a:om_1", "server", "s_topic")
	f.answerNode(DeviceSessionGet, func(string, json.RawMessage) (any, error) { return nil, errors.New("the computer did not answer") })
	if err := s.channelForward(context.Background(), "examplechat", channel.Message{ID: "om_2", Text: "hi", Thread: "chat_a:om_1"}); err == nil {
		t.Fatal("a thread whose conversation could not be looked up was sent on")
	}
	if got := boundThread(s, "chat_a:om_1"); f.sent() != 0 || got != "s_topic" {
		t.Fatalf("%d starts, bound to %q: want none and the thread's conversation kept", f.sent(), got)
	}
}

// In a thread, /new starts the thread over without touching the channel's target, /status says where the thread's
// next message goes, and /stop stops the thread's conversation, not the target's.
func TestChannelThreadCommands(t *testing.T) {
	s, f, sent := threadsChannelService(t, true)
	ctx := context.Background()
	say := func(key string) string { return i18n.T(s.botLang(ctx), "assistant-channels_plugin."+key) }
	s.seedThreadBinding("examplechat", "chat_a:om_1", "server", "s_topic")
	f.setSessions("server", proto.Session{SessionID: "m1", MachineID: "server", Assistant: true},
		proto.Session{SessionID: "s_topic", MachineID: "server", Assistant: true})
	notes := func() string {
		var b strings.Builder
		for _, n := range *sent {
			fmt.Fprintln(&b, n["text"])
		}
		*sent = nil
		return b.String()
	}

	s.channelReceive("examplechat", channel.Message{ID: "om_2", Text: "/stop", Thread: "chat_a:om_1"}, "")
	if !strings.Contains(notes(), say("stopped")) {
		t.Fatal("/stop in a thread did not stop its conversation")
	}
	f.mu.Lock()
	var stopped string
	for _, c := range f.calls {
		if c.Method == "session.interrupt" {
			var p map[string]any
			_ = json.Unmarshal(c.Params, &p)
			stopped, _ = p["session_id"].(string)
		}
	}
	f.mu.Unlock()
	if stopped != "s_topic" {
		t.Fatalf("/stop in a thread interrupted %q, want the thread's conversation", stopped)
	}

	s.channelReceive("examplechat", channel.Message{ID: "om_3", Text: "/new", Thread: "chat_a:om_1"}, "")
	if got := notes(); !strings.Contains(got, say("thread_next_is_new")) {
		t.Fatalf("/new in a thread said %q", got)
	}
	if boundThread(s, "chat_a:om_1") != "" {
		t.Fatal("/new left the thread bound")
	}
	if rt, err := s.channelTarget(ctx, "examplechat"); err != nil || !rt.main {
		t.Fatalf("/new in a thread moved the channel's target: %+v %v", rt, err)
	}

	s.channelReceive("examplechat", channel.Message{ID: "om_4", Text: "/status", Thread: "chat_a:om_1"}, "")
	if got := notes(); !strings.Contains(got, say("next_new_chat")) {
		t.Fatalf("/status in a started-over thread said %q", got)
	}

	s.channelReceive("examplechat", channel.Message{ID: "om_5", Text: "/new start again", Thread: "chat_a:om_1"}, "")
	if got := boundThread(s, "chat_a:om_1"); f.sent() != 1 || got == "" || got == "s_topic" {
		t.Fatalf("/new with text in a thread: %d starts, bound to %q", f.sent(), got)
	}
	if text, _ := f.lastSend(t)["text"].(string); strings.Contains(text, "/new") || !strings.Contains(text, "start again") {
		t.Fatalf("the new conversation started with %q", text)
	}
}

func TestChannelThreadBindingExpiresBeforePruning(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	s, _, _ := threadsChannelService(t, true)
	s.setChannelTestClock(func() time.Time { return now })
	s.seedThreadBinding("examplechat", "old", "server", "s_old")
	s.setChannelTestClock(func() time.Time { return now.Add(channelThreadsKeepFor + time.Minute) })
	if boundThread(s, "old") != "" {
		t.Fatal("a thread quiet for longer than it is kept still has its conversation")
	}
}

// Two bare larkx direct-chat messages with distinct inbound ids reproduce the 2026-12 cross-chat routing incident:
// the larkx plugin hands /agent messages to the hub without any chat identity, only the inbound message id (and an
// optional group thread) travels on channel.receive. Two rapid /agent turns in different direct chats therefore
// looked like one reply destination to the old fold guard, and the later run's ReplyTo carried the first answer
// into the wrong chat. The ids below are placeholders; only their distinctness matters.
const (
	larkxInboundD = "7000000000000000001" // /agent in one direct chat
	larkxInboundE = "7000000000000000002" // /agent in another direct chat
)

// larkxCrossChatService builds the threaded IM channel fixture with the production channel id "larkx" instead of
// the generic "examplechat", so the run id/ref matches the real sends key (channel:larkx_<inbound id>:<base>).
func larkxCrossChatService(t *testing.T, threads bool) (*Service, *fakeHub) {
	t.Helper()
	s, f, _ := threadsChannelService(t, threads)
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{{
			ID: "larkx", Name: "飞书 /agent", Kind: channel.KindIM, Source: channel.SourcePlugin,
			Installed: true, State: channel.StateConnected,
			Capabilities: channel.Capabilities{Format: channel.FormatPlain, MaxText: 4000, Asks: channel.AsksNone,
				Threads: threads, Push: true},
		}}}, nil
	})
	s.forgetChannelList()
	return s, f
}

// assertLarkxRefBoundTo reports whether ref is the run ref built for inbound id: "<channel>_<id>:<base>".
func assertLarkxRefBoundTo(t *testing.T, ref, channelID, inboundID string) {
	t.Helper()
	prefix := channelID + "_" + inboundID + ":"
	if !strings.HasPrefix(ref, prefix) {
		t.Fatalf("ref %q is not bound to inbound %s (want prefix %q)", ref, inboundID, prefix)
	}
}

// TestLarkxBareDMDifferentChatsRouteIndependently reproduces the incident shape: two bare larkx direct-chat /agent
// messages (no Chat/ChatID/ChatKind on the wire) arrive in quick succession on one channel while the first turn is
// still running. They must stay two runs and their answers must be sent back under their own inbound message ids.
func TestLarkxBareDMDifferentChatsRouteIndependently(t *testing.T) {
	s, f := larkxCrossChatService(t, true)
	msgD := channel.Message{ID: larkxInboundD, Text: "总结昨天的信息"}
	msgE := channel.Message{ID: larkxInboundE, Text: "总结这个feature-map quick start 是做什么的"}
	if err := s.channelForward(t.Context(), "larkx", msgD); err != nil {
		t.Fatal(err)
	}
	if err := s.channelForward(t.Context(), "larkx", msgE); err != nil {
		t.Fatal(err)
	}

	runs := s.channelRuns("larkx")
	if len(runs) != 2 {
		t.Fatalf("bare larkx DM messages from different chats were folded: %+v", runs)
	}
	byReply := map[string]channel.Run{}
	for _, r := range runs {
		if r.ReplyTo == "" {
			t.Fatalf("run %s lost its ReplyTo", r.ID)
		}
		byReply[r.ReplyTo] = r
		if got := r.Ext["reply_scope"]; got != "message:"+r.ReplyTo {
			t.Fatalf("run %s reply_scope = %q, want message:%s", r.ID, got, r.ReplyTo)
		}
	}
	for _, id := range []string{larkxInboundD, larkxInboundE} {
		r, ok := byReply[id]
		if !ok {
			t.Fatalf("no run bound to inbound %s: %+v", id, runs)
		}
		if want := "larkx_" + id; r.ID != want {
			t.Fatalf("run id for %s = %q, want %q", id, r.ID, want)
		}
	}
	for _, r := range runs {
		waitUntil(t, func() bool { _, live := s.channelRunByID(r.ID); return live != nil })
	}

	// The node echoes the client_msg_id on the user items, and each turn ends with its own answer.
	f.setItems(
		proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: msgD.Text,
			ClientMsgID: channel.ClientMsgID("larkx", msgD.ID)},
		proto.Item{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "D-ANSWER-1208-SUMMARY"},
		proto.Item{Seq: 3, Role: "user", Kind: proto.KindText, Text: msgE.Text,
			ClientMsgID: channel.ClientMsgID("larkx", msgE.ID)},
		proto.Item{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "E-ANSWER-FEATUREMAP"},
	)
	s.channelTurnEnded(t.Context(), "server", "m1")
	waitUntil(t, func() bool { return len(f.appParams(AppChannels, ChannelsSend)) == 2 })
	waitUntil(t, func() bool { return len(s.channelRuns("larkx")) == 0 })

	replies := f.appParams(AppChannels, ChannelsSend)
	if len(replies) != 2 {
		t.Fatalf("want 2 channel.send calls, got %d: %+v", len(replies), replies)
	}
	got := map[string]map[string]any{}
	for _, p := range replies {
		replyTo, _ := p["reply_to"].(string)
		got[replyTo] = p
		if p["kind"] != channel.OutAnswer {
			t.Errorf("send for %s kind = %v, want %q", replyTo, p["kind"], channel.OutAnswer)
		}
	}
	want := map[string]string{
		larkxInboundD: "D-ANSWER-1208-SUMMARY",
		larkxInboundE: "E-ANSWER-FEATUREMAP",
	}
	for id, text := range want {
		p, ok := got[id]
		if !ok {
			t.Fatalf("missing reply bound to inbound %s; replies=%+v", id, replies)
		}
		if p["text"] != text {
			t.Fatalf("answer for %s = %q, want %q (cross-chat routing)", id, p["text"], text)
		}
		assertLarkxRefBoundTo(t, p["ref"].(string), "larkx", id)
	}
}

// TestLarkxBareDMRealProjectionOrder covers the production transcript shape: the manager projection stores the
// rendered user item without client_msg_id, and the queued second input is appended only after the first answer.
// Answer extraction then anchors each run by its probe and the turn boundary, not by an echoed id.
func TestLarkxBareDMRealProjectionOrder(t *testing.T) {
	s, f := larkxCrossChatService(t, true)
	msgD := channel.Message{ID: larkxInboundD, Text: "总结昨天的信息"}
	msgE := channel.Message{ID: larkxInboundE, Text: "总结这个feature-map quick start 是做什么的"}
	if err := s.channelForward(t.Context(), "larkx", msgD); err != nil {
		t.Fatal(err)
	}
	if err := s.channelForward(t.Context(), "larkx", msgE); err != nil {
		t.Fatal(err)
	}
	if runs := s.channelRuns("larkx"); len(runs) != 2 {
		t.Fatalf("real-shape messages were folded: %+v", runs)
	}

	// Rendered ChannelMessage wrapper (the probe text appears inside it), no client_msg_id, clean turn order.
	f.setItems(
		proto.Item{Seq: 1, Role: "user", Kind: proto.KindText,
			Text: "<persona-context kind=\"context\" title=\"飞书 /agent\">\n" + msgD.Text},
		proto.Item{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "D-ANSWER-1208-SUMMARY"},
		proto.Item{Seq: 3, Role: "user", Kind: proto.KindText,
			Text: "<persona-context kind=\"context\" title=\"飞书 /agent\">\n" + msgE.Text},
		proto.Item{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "E-ANSWER-FEATUREMAP"},
	)
	s.channelTurnEnded(t.Context(), "server", "m1")
	waitUntil(t, func() bool { return len(f.appParams(AppChannels, ChannelsSend)) == 2 })

	replies := f.appParams(AppChannels, ChannelsSend)
	if len(replies) != 2 {
		t.Fatalf("want 2 replies, got %d: %+v", len(replies), replies)
	}
	gotText := map[string]string{}
	for _, p := range replies {
		replyTo, _ := p["reply_to"].(string)
		text, _ := p["text"].(string)
		gotText[replyTo] = text
		assertLarkxRefBoundTo(t, p["ref"].(string), "larkx", replyTo)
	}
	if gotText[larkxInboundD] != "D-ANSWER-1208-SUMMARY" {
		t.Errorf("D reply = %q, want D answer", gotText[larkxInboundD])
	}
	if gotText[larkxInboundE] != "E-ANSWER-FEATUREMAP" {
		t.Errorf("E reply = %q, want E answer", gotText[larkxInboundE])
	}
}

// TestLarkxBareDMSameDestinationFolds pins the other half of the model: the regression guard must not ban folding
// outright. Two messages that really share a reply destination still merge into one run and one answer.
func TestLarkxBareDMSameDestinationFolds(t *testing.T) {
	t.Run("legacy non-thread channel folds bare messages", func(t *testing.T) {
		s, _, _ := threadsChannelService(t, false)
		if err := s.channelForward(t.Context(), "examplechat", channel.Message{ID: "m1", Text: "first"}); err != nil {
			t.Fatal(err)
		}
		if err := s.channelForward(t.Context(), "examplechat", channel.Message{ID: "m2", Text: "second"}); err != nil {
			t.Fatal(err)
		}
		runs := s.channelRuns("examplechat")
		if len(runs) != 1 {
			t.Fatalf("same destination must fold, got %d runs: %+v", len(runs), runs)
		}
		r := runs[0]
		if r.ReplyTo != "m2" || r.ID != "examplechat_m2" {
			t.Fatalf("fold owner = id %s reply %s, want examplechat_m2/m2", r.ID, r.ReplyTo)
		}
		if len(r.Folded) != 1 || r.Folded[0].ReplyTo != "m1" {
			t.Fatalf("folded list = %+v, want m1", r.Folded)
		}
	})

	t.Run("shared external thread folds on a thread-capable channel", func(t *testing.T) {
		s, _, _ := threadsChannelService(t, true)
		// In the admission flow the first delivered turn commits the thread-to-conversation binding before the next
		// receipt is delivered; seed it here so both forwards route to the same session.
		if !s.seedThreadBinding("examplechat", "chat:root", "server", "m1") {
			t.Fatal("could not seed the shared thread binding")
		}
		msg := func(id string) channel.Message {
			return channel.Message{ID: id, Text: id, Thread: "chat:root"}
		}
		if err := s.channelForward(t.Context(), "examplechat", msg("t1")); err != nil {
			t.Fatal(err)
		}
		if err := s.channelForward(t.Context(), "examplechat", msg("t2")); err != nil {
			t.Fatal(err)
		}
		runs := s.channelRuns("examplechat")
		if len(runs) != 1 {
			t.Fatalf("shared thread must fold, got %d runs: %+v", len(runs), runs)
		}
		r := runs[0]
		if r.ReplyTo != "t2" || len(r.Folded) != 1 || r.Folded[0].ReplyTo != "t1" {
			t.Fatalf("shared-thread fold wrong: owner=%s reply=%s folded=%+v", r.ID, r.ReplyTo, r.Folded)
		}
	})
}
