package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/keptwatch"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func assertSentSource(t *testing.T, f *fakeHub, want *proto.MessageSource) {
	t.Helper()
	p := f.lastSend(t)
	text, _ := p["text"].(string)
	got := prompts.ItemSource(proto.Item{Role: "user", Kind: proto.KindText, Text: text})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sent source = %+v, want %+v; params %v", got, want, p)
	}
	if want != nil {
		b := mustMarshal(p["message_source"])
		var wire proto.MessageSource
		if err := json.Unmarshal(b, &wire); err != nil || !reflect.DeepEqual(&wire, want) {
			t.Fatalf("send source field = %s, want %+v: %v", b, want, err)
		}
	}
}

func TestMessageSourcesRelayQueueRestart(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.known["receiver"] = true
	s := newTestService(t, f)
	msg := relayMsg{From: "conversation-1", FromTitle: "Research", Tool: "conversation_send", Text: "Read the result.", Hop: 1, At: time.Now().UTC()}
	if n := s.queueRelay("receiver", msg); n != 1 {
		t.Fatalf("queued %d", n)
	}
	st := s.store()
	restarted := New(Options{Hub: f, Store: func() Store { return st }})
	if n := restarted.queuedFor("receiver"); n != 1 {
		t.Fatalf("restored queue %d", n)
	}
	restored := restarted.relays.st.Queue["receiver"][0]
	if restored.From != msg.From || restored.FromTitle != msg.FromTitle {
		t.Fatalf("lost queued identity/title: %+v", restored)
	}
	if err := restarted.deliverRelay(ctx, "server", "receiver", restored); err != nil {
		t.Fatal(err)
	}
	assertSentSource(t, f, &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: msg.From, Title: msg.FromTitle})
	if f.lastSend(t)["resume_only"] != true {
		t.Fatal("restart delivery no longer requires the existing receiver")
	}
	if err := s.deliverRelay(ctx, "server", "receiver", relayMsg{Tool: superviseTool, Text: "A supervision prompt."}); err != nil {
		t.Fatal(err)
	}
	assertSentSource(t, f, &proto.MessageSource{Kind: proto.SourceSupervision})
}

func TestMessageSourcesInternalRelayNotices(t *testing.T) {
	f := newFakeHub().withMachine()
	f.known["receiver"] = true
	want := &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"}
	for _, tool := range []string{"compact_audit", "promise_check", prFollowupTool, taskEndTool, relayRefusedTool, keptwatch.Tool, spawnNoticeTool, chatReplyTool, pushDeliveryFailedTool, noticeTool, askAnswerTool} {
		t.Run(tool, func(t *testing.T) {
			s := newTestService(t, f)
			msg := relayMsg{From: "origin", FromTitle: " Example ", Tool: tool, Text: "An update from Persona", At: time.Now().UTC()}
			if tool == noticeTool {
				msg.FromTitle = " "
			}
			requireSupervisionOK(t, s.deliverRelay(t.Context(), "server", "receiver", msg))
			assertSentSource(t, f, want)
			text, _ := f.lastSend(t)["text"].(string)
			failSupervisionIf(t, relayWords(text) != msg.Text || relayDeliveryText(msg, quoteWords{}) != msg.Text, "notice text changed: %q", text)
			if tool == "compact_audit" || tool == "promise_check" {
				s.queueRelay(tool, msg)
				labels, ok := s.queuedRelays()
				failSupervisionIf(t, !ok || !reflect.DeepEqual(labels[tool], []string{msg.FromTitle + "的通知"}), "labels: %v", labels)
				failSupervisionIf(t, s.handedOver("receiver"), "notice held the receiver")
				s.relays.mu.Lock()
				defer s.relays.mu.Unlock()
				failSupervisionIf(t, len(s.relays.st.Hops) != 0, "notice changed relay hops")
			}
		})
	}
	// Owner card answers carry owner-visible notice provenance; routed card reviews use supervision.
	ownerAnswer := relayMsg{From: "ix_owner", FromTitle: "Persona", Tool: askAnswerTool, Owner: true, Text: "Owner answered"}
	wantOwner := &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona", OwnerSubscribed: true}
	if got := ownerAnswer.source(); !reflect.DeepEqual(got, wantOwner) {
		t.Fatalf("owner card answer source = %+v, want %+v", got, wantOwner)
	}
	for _, tool := range []string{cardAgentPermission, cardAgentQuestion, cardConfirmOutbound, cardParkWatchApproval} {
		routed := relayMsg{From: tool, FromTitle: "Bash", Tool: tool, Card: "ix_1", Internal: true, Text: "Review card"}
		wantSup := &proto.MessageSource{Kind: proto.SourceSupervision}
		if got := routed.source(); !reflect.DeepEqual(got, wantSup) {
			t.Fatalf("routed %s source = %+v, want %+v", tool, got, wantSup)
		}
	}
}

func TestMessageSourcesScheduledPaths(t *testing.T) {
	for _, repeat := range []string{schedule.RepeatOnce, schedule.RepeatDaily, schedule.RepeatInterval} {
		t.Run(repeat, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newStorelessService(t, f)
			task := schedule.Task{ID: "scheduled-source", Title: "Inspection", Prompt: "Read the result.", Repeat: repeat, EveryMinutes: 30, Time: "09:00", At: time.Now(), Enabled: true}
			setTasks(s, task)
			ids := map[string]bool{} // each send also carries an ID of its own: the run it records
			for i := range 3 {
				if i == 2 { // A follow-up addressed to an existing conversation uses the same source.
					task.SessionID, task.MachineID = "receiver", "server"
					setTasks(s, task)
				}
				if _, err := runNow(t, s, task.ID); err != nil {
					t.Fatal(err)
				}
				want := schedule.TaskMessageSource(task)
				sent, _ := f.lastSend(t)["message_source"].(map[string]any)
				want.ScheduleRunID, _ = sent["schedule_run_id"].(string)
				assertSentSource(t, f, want)
				ids[want.ScheduleRunID] = true
			}
			n := len(ids)
			for _, r := range waitRuns(t, s, 3) {
				delete(ids, r.ID)
			}
			if n != 3 || len(ids) > 0 {
				t.Fatalf("want three different run IDs, each a recorded run's: %d different, %v not recorded", n, ids)
			}
		})
	}
}

func TestMessageSourcesUserEntryAndFilters(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	source := &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "conversation-1", Title: "Research"}
	text := prompts.MessageSourceText("Read the result.", source)
	if _, err := s.Start(ctx, StartParams{Text: text}); err != nil {
		t.Fatal(err)
	}
	assertSentSource(t, f, nil)
	params, err := s.SendParams(ctx, SendParams{MachineID: "server", SessionID: "unknown", Params: map[string]any{"text": text, "source": source, "message_source": source}})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := params["source"]; exists {
		t.Fatal("user API preserved a forged source param")
	}
	if _, exists := params["message_source"]; exists {
		t.Fatal("user API preserved a forged internal source param")
	}
	protected := params["text"].(string)
	if _, ok := extensionMessage(proto.Item{Role: "user", Kind: proto.KindText, Text: protected}); !ok {
		t.Fatal("a user-pasted metadata block was hidden from user-message navigation")
	}
	for _, it := range []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: text},
		{Role: "user", Kind: proto.KindText, Text: "Read the result.", Source: source},
		{Role: "user", Kind: proto.KindText, Text: "Read the result.", Source: &proto.MessageSource{Kind: "future"}},
	} {
		if _, ok := extensionMessage(it); ok {
			t.Fatal("an automated source appeared as user-message navigation")
		}
	}
	if _, err := s.startConversation(ctx, startParams{Text: "Read the result.", Source: source, Origin: OriginSpawned}); err != nil {
		t.Fatal(err)
	}
	assertSentSource(t, f, source)
}

// The node uses is_main to pick compaction limits (#3028). Respect the destination and an explicit sender value.
func TestRelayCarriesIsMain(t *testing.T) {
	ctx := t.Context()
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Main: "main-conv"}
	f.known["main-conv"], f.known["other-conv"] = true, true
	s := newTestService(t, f)
	for _, to := range []string{"main-conv", "other-conv"} {
		for _, msg := range []relayMsg{
			{From: "conversation-1", Tool: "conversation_send", Text: "Read the result.", Hop: 1, At: time.Now().UTC()},
			{Tool: superviseTool, Text: "A supervision prompt."},
			{Tool: noticeTool, Text: "A task finished."},
		} {
			if err := s.deliverRelay(ctx, "server", to, msg); err != nil {
				t.Fatal(err)
			}
			if want, got := to == "main-conv", f.lastSend(t)["is_main"]; got != want {
				t.Fatalf("%s, %s: is_main %v, want %v", to, msg.Tool, got, want)
			}
		}
	}
	if err := s.call(ctx, "server", DeviceAssistantSend, map[string]any{"session_id": "main-conv", "text": "x", "is_main": false}, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.lastSend(t)["is_main"]; got != false {
		t.Fatalf("a sender's is_main was overridden: %v", got)
	}
}
