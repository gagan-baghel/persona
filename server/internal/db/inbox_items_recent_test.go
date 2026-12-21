package db

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestRecentInboxItemsBoundedTargetScopedAndNoStarvation(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	rows := []InboxRow{
		{ID: "item-old", Data: []byte(`{"id":"item-old","source":"lark","kind":"group","lark":{"feed_id":"oc_target"},"context":"https://tracker.example.com/item?id=old"}`), UpdatedAt: now.Add(-40 * 24 * time.Hour)},
		{ID: "item-other-src", Data: []byte(`{"id":"item-other-src","source":"mail","kind":"mail","mail":{"thread":"oc_target"},"context":"https://tracker.example.com/item?id=mail"}`), UpdatedAt: now.Add(-1 * time.Hour)},
		{ID: "item-vis-excl", Data: []byte(`{"id":"item-vis-excl","source":"lark","kind":"group","visibility_excluded":true,"lark":{"feed_id":"oc_target"},"context":"https://tracker.example.com/item?id=hidden"}`), UpdatedAt: now.Add(-1 * time.Minute)},
		{ID: "item-merged", Data: []byte(`{"id":"item-merged","source":"lark","kind":"group","merged_into":"item-new","lark":{"feed_id":"oc_target"},"context":"https://tracker.example.com/item?id=merged"}`), UpdatedAt: now.Add(-1 * time.Minute)},
		{ID: "item-bot", Data: []byte(`{"id":"item-bot","source":"larkcli","kind":"bot","connector":{"thread":"larkcli:chat:oc_target"},"context":"https://tracker.example.com/item?id=bot"}`), UpdatedAt: now.Add(-1 * time.Minute)},
		{ID: "item-bot-handoff", Data: []byte(`{"id":"item-bot-handoff","source":"larkcli","kind":"bot_handoff","connector":{"thread":"larkcli:chat:oc_target"},"context":"https://tracker.example.com/item?id=handoff"}`), UpdatedAt: now.Add(-1 * time.Minute)},
		{ID: "item-mid", Data: []byte(`{"id":"item-mid","source":"larkcli","kind":"group","connector":{"thread":"larkcli:chat:oc_target:om_t1"},"context":"https://tracker.example.com/item?id=2"}`), UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "item-tie-a", Data: []byte(`{"id":"item-tie-a","source":"lark","kind":"group","lark":{"feed_id":"oc_target"},"context":"https://tracker.example.com/item?id=a"}`), UpdatedAt: now.Add(-5 * time.Minute)},
		{ID: "item-tie-b", Data: []byte(`{"id":"item-tie-b","source":"lark","kind":"group","connector":{"tags":[{"key":"chat","value":"oc_target"}]},"context":"https://tracker.example.com/item?id=b"}`), UpdatedAt: now.Add(-5 * time.Minute)},
	}
	// Seed 150 newer rows for unrelated busy chats to prove pre-LIMIT SQL target filtering prevents starvation.
	for i := 0; i < 150; i++ {
		id := fmt.Sprintf("busy-other-%03d", i)
		rows = append(rows, InboxRow{
			ID:        id,
			Data:      []byte(fmt.Sprintf(`{"id":%q,"source":"lark","kind":"group","lark":{"feed_id":"oc_busy_%d"},"context":"https://noise.example.com/item?id=%d"}`, id, i, i)),
			UpdatedAt: now.Add(-time.Duration(i+1) * time.Second),
		})
	}
	if err := d.PutInboxItems(ctx, rows); err != nil {
		t.Fatal(err)
	}

	got, err := d.RecentInboxItems(ctx, []string{"lark", "larkcli"}, []string{"oc_target"}, now.Add(-30*24*time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, raw := range got {
		var m struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	// Ordered by updated_at DESC, id DESC; excludes old, other-source, visibility_excluded, merged_into, bot, bot_handoff, and busy unrelated chats.
	if want := []string{"item-tie-b", "item-tie-a", "item-mid"}; !slices.Equal(ids, want) {
		t.Fatalf("RecentInboxItems ids = %v, want %v", ids, want)
	}

	// Limit caps results deterministically newest-first with id DESC tie-breaker.
	capped, err := d.RecentInboxItems(ctx, []string{"lark", "larkcli"}, []string{"oc_target"}, now.Add(-30*24*time.Hour), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(capped) != 1 {
		t.Fatalf("capped len = %d, want 1", len(capped))
	}
	var top struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(capped[0], &top); err != nil || top.ID != "item-tie-b" {
		t.Fatalf("capped[0] = %q (err=%v), want item-tie-b", top.ID, err)
	}

	// Empty sources is a safe no-op.
	empty, err := d.RecentInboxItems(ctx, nil, []string{"oc_target"}, now.Add(-30*24*time.Hour), 10)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty sources = (%d, %v), want (0, nil)", len(empty), err)
	}

	// Nil targetForms must match unfiltered (not evaluate cardinality(NULL) = 0 as SQL NULL).
	unfiltered, err := d.RecentInboxItems(ctx, []string{"lark"}, nil, now.Add(-30*24*time.Hour), 10)
	if err != nil {
		t.Fatalf("nil targetForms query failed: %v", err)
	}
	if len(unfiltered) != 10 {
		t.Fatalf("nil targetForms len = %d, want 10", len(unfiltered))
	}
}
