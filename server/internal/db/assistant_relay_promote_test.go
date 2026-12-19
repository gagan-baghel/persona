package db

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPromoteRelayLaterAtomic(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	if err := d.PutSetting(ctx, "assistant.delayed_waits", json.RawMessage(`{"revision":1,"waits":[{"id":"target-wait","kind":"conversation_fanout_wake","fanout":{"target":"receiver"}},{"id":"other-wait","kind":"conversation_fanout_wake","fanout":{"target":"other"}},{"id":"other-kind","kind":"scheduled_oneoff_retry"}]}`)); err != nil {
		t.Fatal(err)
	}
	state := json.RawMessage(`{"queue":{"receiver":[{"text":"kept note"}]}}`)
	id, err := d.AppendRelayLater(ctx, RelayLaterRow{ConversationID: "receiver", Tool: "conversation_send", QueuedAt: time.Now(), Payload: json.RawMessage(`{"text":"kept note"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.PutSetting(ctx, "assistant.relay", json.RawMessage(`{"queue":{}}`)); err != nil {
		t.Fatal(err)
	}
	var before json.RawMessage
	rev, _, err := d.SettingWithRevision(ctx, "assistant.relay", &before)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []struct {
		name, conversation string
		ids                []int64
		revision           int64
	}{{"stale revision", "receiver", []int64{id}, rev + 1}, {"wrong receiver", "other", []int64{id}, rev}, {"consumed row", "receiver", []int64{id, id + 1}, rev}} {
		t.Run(attempt.name, func(t *testing.T) {
			_, saved, err := d.PromoteRelayLater(ctx, attempt.conversation, attempt.ids, attempt.revision, state)
			if err != nil || saved {
				t.Fatalf("saved=%v err=%v", saved, err)
			}
			var current json.RawMessage
			gotRev, _, err := d.SettingWithRevision(ctx, "assistant.relay", &current)
			if err != nil || gotRev != rev || string(current) != string(before) {
				t.Fatalf("queue changed: rev=%d state=%s err=%v", gotRev, current, err)
			}
			rows, _, err := d.LoadRelayLater(ctx)
			if err != nil || len(rows) != 1 {
				t.Fatalf("lost rows: %v %v", rows, err)
			}
		})
	}
	var beforeWaits json.RawMessage
	if _, err := d.Setting(ctx, "assistant.delayed_waits", &beforeWaits); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(beforeWaits), "target-wait") {
		t.Fatal("failed transaction cancelled deadline")
	}
	next, saved, err := d.PromoteRelayLater(ctx, "receiver", []int64{id}, rev, state)
	if err != nil || !saved || next <= rev {
		t.Fatalf("saved=%v rev=%d err=%v", saved, next, err)
	}
	var waits json.RawMessage
	if _, err := d.Setting(ctx, "assistant.delayed_waits", &waits); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(waits), "target-wait") || !strings.Contains(string(waits), "other-wait") || !strings.Contains(string(waits), "other-kind") {
		t.Fatalf("deadline cleanup: %s", waits)
	}
	rows, _, err := d.LoadRelayLater(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("remaining: %v %v", rows, err)
	}
	if _, saved, err := d.PromoteRelayLater(ctx, "receiver", []int64{id}, next, state); err != nil || saved {
		t.Fatalf("replayed promotion: %v %v", saved, err)
	}
}
