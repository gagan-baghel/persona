package integration_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

// #31663: lark-bridge connector events arrive with source "larkbridge" and numeric chat IDs in
// thing.Thread and TagChat. BuildExternalPath must normalize them to canonical provider "lark"
// chat/thread references so chat-level watch_source rules match.
func TestBuildExternalPathLarkbridge(t *testing.T) {
	const chat = "7000000000000000001"
	const topic = "7000000000000000002"

	t.Run("group message with numeric chat tag", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat,
			Kind:   "group",
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat, Name: "Release Group"}},
		}
		path := inboxview.BuildExternalPath("larkbridge", "", "", false, "", "", "", false, "", 1, thing)
		if len(path) != 2 {
			t.Fatalf("path = %+v, want [chat, provider]", path)
		}
		if path[0].Provider != "lark" || path[0].Container.Kind != "chat" || path[0].Container.ID != chat || path[0].Item.ID != "" {
			t.Fatalf("path[0] = %+v, want lark chat/%s with no item", path[0], chat)
		}
		if path[1].Provider != "lark" || path[1].Container.ID != "" || path[1].Item.ID != "" {
			t.Fatalf("path[1] = %+v, want bare lark provider", path[1])
		}
	})

	t.Run("topic reply expands to chat-level watch ref", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat + ":" + topic,
			Kind:   "group",
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat, Name: "Release Group"}},
		}
		path := inboxview.BuildExternalPath("larkbridge", "", "", false, "", "", "", false, "", 1, thing)
		if len(path) != 3 {
			t.Fatalf("path = %+v, want [thread, chat, provider]", path)
		}
		if path[0].Provider != "lark" || path[0].Container.Kind != "chat" || path[0].Container.ID != chat ||
			path[0].Item.Kind != "thread" || path[0].Item.ID != topic {
			t.Fatalf("path[0] = %+v, want lark chat/%s thread/%s", path[0], chat, topic)
		}
		if path[1].Provider != "lark" || path[1].Container.Kind != "chat" || path[1].Container.ID != chat || path[1].Item.ID != "" {
			t.Fatalf("path[1] = %+v, want lark chat/%s with no item", path[1], chat)
		}
	})

	t.Run("tag-less top-level message falls back to thread as chat ID", func(t *testing.T) {
		thing := connector.InboxThing{Thread: chat, Kind: "group"}
		ref := inboxview.LarkRef("", 1, thing)
		if ref.Provider != "lark" || ref.Container.Kind != "chat" || ref.Container.ID != chat || ref.Item.ID != "" {
			t.Fatalf("LarkRef = %+v, want lark chat/%s with no item", ref, chat)
		}
		path := inboxview.BuildExternalPath("larkbridge", "", "", false, "", "", "", false, "", 1, thing)
		if len(path) != 2 || path[0].Provider != "lark" || path[0].Container.Kind != "chat" || path[0].Container.ID != chat {
			t.Fatalf("path = %+v, want lark chat/%s", path, chat)
		}
	})

	t.Run("via larkbridge routes through LarkRef", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat,
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat}},
		}
		path := inboxview.BuildExternalPath("custom_recipe", "larkbridge", "", false, "", "", "", false, "", 1, thing)
		if len(path) != 2 || path[0].Provider != "lark" || path[0].Container.Kind != "chat" || path[0].Container.ID != chat {
			t.Fatalf("via larkbridge path = %+v, want lark chat/%s", path, chat)
		}
	})

	t.Run("projects chat and thread entities through canonical lark path", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat + ":" + topic,
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat, Name: "Release Group"}},
		}
		path := inboxview.BuildExternalPath("larkbridge", "", "", false, "", "", "", false, "", 1, thing)
		if _, err := externalbindingadapt.Path(path[0]); err != nil {
			t.Fatalf("externalbindingadapt.Path: %v", err)
		}
		options := projectEntities(t, inboxview.NewItem(path, "Deploy check", "Release Group"))
		if len(options) != 2 || options[0].Kind != "thread" || options[0].Ref.Item.ID != topic ||
			options[1].Kind != "chat" || options[1].Ref.Container.ID != chat {
			t.Fatalf("larkbridge entities = %+v, want thread/%s + chat/%s", options, topic, chat)
		}
	})
}

// #31663: end-to-end standalone watch_source matching for larkbridge group messages and topic replies,
// including WatchOnly bypassing TierNoise folding in externalInboxGate.
func TestLarkbridgeStandaloneWatchMatchesAndBypassesTierNoise(t *testing.T) {
	const chatID = "7000000000000000001"
	const topicHitID = "7000000000000000002"
	const topicMissID = "7000000000000000003"
	const noiseChatID = "7000000000000000004"

	base := openStore(t)
	doneCh := make(chan string, 16)
	st := &reconStore{observedStore: base, progressDoneCh: doneCh}
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	since := now.Add(-5 * time.Minute)

	// Register standalone watch_source rules using provider="lark" with numeric chat IDs.
	for _, spec := range []struct {
		id       w.ExternalWatchID
		provider w.ExternalProvider
		chat     w.ExternalRefID
		title    string
	}{
		{"watch-larkbridge-deploy", "lark", chatID, "Release deploy alerts"},
		// Also verify explicit provider="larkbridge" normalizes to canonical provider="lark".
		{"watch-larkbridge-noise", "larkbridge", noiseChatID, "Noise bypass deploy alerts"},
	} {
		watchIn, err := externalbindingadapt.WatchInput(w.ExternalWatchInput{
			Title:       spec.title,
			ExternalRef: w.ExternalRef{Provider: spec.provider, Container: w.ExternalRefNode{Kind: "chat", ID: spec.chat}},
			PreFilter:   w.ExternalPreFilter{Keywords: []string{"deploy"}},
			OnMatch:     w.ExternalWatchActionNotify,
			MachineID:   "server",
			SessionID:   "main",
		})
		if err != nil {
			t.Fatalf("WatchInput(%s): %v", spec.id, err)
		}
		if watchIn.ExternalRef.Provider != "lark" || watchIn.ExternalRef.Container.Kind != "chat" || watchIn.ExternalRef.Container.ID != spec.chat {
			t.Fatalf("WatchInput(%s) ref = %+v, want lark chat/%s", spec.id, watchIn.ExternalRef, spec.chat)
		}
		if _, err := st.CreateExternalWatch(ctx, spec.id, watchIn, since); err != nil {
			t.Fatalf("CreateExternalWatch(%s): %v", spec.id, err)
		}
	}

	// Seed an ordinary larkbridge group item explicitly marked TierNoise to prove externalInboxGate lets
	// standalone WatchOnly events bypass default noise folding.
	noisePath := inboxview.BuildExternalPath("larkbridge", "", "", false, "", "", "", false, "", 1, connector.InboxThing{
		Thread: noiseChatID, Kind: "group",
		Tags: []connector.Tag{{Key: connector.TagChat, Value: noiseChatID, Name: "Ops Noise Group"}},
	})
	seedItems(t, base, assistant.InboxItem{
		ID: "lb-noise-1", Source: "larkbridge", Kind: "group", Tier: assistant.TierNoise,
		TriagedAt: "lb_noise_cursor", TriageRev: 1, Last: "lb_noise_cursor",
		Title: "Ops Noise Group", Preview: "Urgent deploy window opening", Sender: "Dave",
		StartedAt: since, UpdatedAt: now, ExternalPath: noisePath,
		Connector: &assistant.InboxConnector{
			Thread: noiseChatID,
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: noiseChatID, Name: "Ops Noise Group"}},
		},
	})
	if err := base.SaveExternalInboxItems(ctx, nil, []w.ExternalInboxEvent{{
		Key: "ev-lb-noise", Ref: noisePath[0], Path: noisePath, InboxID: "lb-noise-1",
		Cursor: "lb_noise_cursor", Title: "Ops Noise Group", Summary: "Urgent deploy window opening",
		Senders: []string{"Dave"}, WatchOnly: true,
	}}, now); err != nil {
		t.Fatalf("SaveExternalInboxItems: %v", err)
	}

	notifyCh := make(chan assistant.NotifyRequest, 16)
	hub := &reconHub{
		inboxCfgJSON: json.RawMessage(`{}`),
		hello:        assistant.Hello{Locale: "en"},
		notifyCh:     notifyCh,
	}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}})

	// Ingest a top-level matching group message, a matching topic reply, and a non-matching message via InboxCollected.
	if err := s.InboxCollected(ctx, w.InboxRound{
		Round: w.RoundFull,
		Sources: []w.InboxSource{{
			ID: "larkbridge",
			Things: []connectorwire.InboxThing{
				{
					Thread: chatID, Kind: "group", Last: "lb_top_hit_1", At: now,
					Title: "Release Group", Preview: "Please verify the deploy rollout", Sender: "Alice",
					Tags: []connector.Tag{{Key: connector.TagChat, Value: chatID, Name: "Release Group"}},
				},
				{
					Thread: chatID + ":" + topicHitID, Kind: "group", Last: "lb_topic_hit_1", At: now,
					Title: "Release Group", Preview: "Follow-up on deploy pipeline", Sender: "Carol",
					Tags: []connector.Tag{{Key: connector.TagChat, Value: chatID, Name: "Release Group"}},
				},
				{
					Thread: chatID + ":" + topicMissID, Kind: "group", Last: "lb_topic_miss_1", At: now,
					Title: "Release Group", Preview: "Lunch plans for today", Sender: "Bob",
					Tags: []connector.Tag{{Key: connector.TagChat, Value: chatID, Name: "Release Group"}},
				},
			},
		}},
	}); err != nil {
		t.Fatalf("InboxCollected: %v", err)
	}

	// Verify captured events before starting the worker: all 4 events are WatchOnly with canonical lark chat refs.
	ready, err := base.ReadyExternalInboxEvents(ctx, now.Add(time.Minute), 20)
	if err != nil {
		t.Fatalf("ReadyExternalInboxEvents: %v", err)
	}
	wantKeys := map[string]bool{}
	foundTopLevel, foundTopic := false, false
	for _, ev := range ready {
		wantKeys[ev.Key] = true
		if !ev.WatchOnly {
			t.Fatalf("standalone watch event lost WatchOnly=true: %+v", ev)
		}
		if ev.Ref.Provider != "lark" || ev.Ref.Container.Kind != "chat" {
			t.Fatalf("captured event ref = %+v, want canonical lark chat", ev.Ref)
		}
		if ev.Ref.Container.ID == chatID && ev.Ref.Item.ID == "" {
			foundTopLevel = true
		}
		if ev.Ref.Container.ID == chatID && ev.Ref.Item.Kind == "thread" && ev.Ref.Item.ID == topicHitID {
			foundTopic = true
		}
	}
	if len(wantKeys) != 4 || !foundTopLevel || !foundTopic {
		t.Fatalf("expected 4 captured larkbridge watch events (top=%v topic=%v), got %d: %+v", foundTopLevel, foundTopic, len(wantKeys), ready)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.Run(runCtx)

	deadline := time.After(10 * time.Second)
	for len(wantKeys) > 0 {
		select {
		case key := <-doneCh:
			delete(wantKeys, key)
		case <-deadline:
			t.Fatalf("timed out waiting for larkbridge watch worker completion, remaining=%v", wantKeys)
		}
	}

	// Alice (top-level group), Carol (topic reply), and Dave (TierNoise bypassed via WatchOnly) must fire; Bob must not.
	var gotAlice, gotCarol, gotDave, gotBob bool
	waitDeadline := time.After(5 * time.Second)
	for !gotAlice || !gotCarol || !gotDave {
		select {
		case n := <-notifyCh:
			text := n.Notification.Title + "\n" + n.Notification.Body
			if strings.Contains(text, "Alice") {
				gotAlice = true
			}
			if strings.Contains(text, "Carol") {
				gotCarol = true
			}
			if strings.Contains(text, "Dave") {
				gotDave = true
			}
			if strings.Contains(text, "Bob") {
				gotBob = true
			}
		case <-waitDeadline:
			t.Fatalf("missing larkbridge watch notifications: gotAlice=%v gotCarol=%v gotDave=%v", gotAlice, gotCarol, gotDave)
		}
	}
	select {
	case extra := <-notifyCh:
		if strings.Contains(extra.Notification.Title+"\n"+extra.Notification.Body, "Bob") {
			gotBob = true
		}
	default:
	}
	if gotBob {
		t.Fatal("non-matching larkbridge message must not fire watch notification")
	}
}
