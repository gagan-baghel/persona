package db

import (
	"context"
	"testing"
	"time"
)

// TestLarkxPeerUserForChatOnlyMatchesDirectChats locks the kind='dm' filter:
// a group/mention chat's connector "sender" tag is the message author, not a
// DM peer, and must not be resolved as the larkx_send_dm target.
func TestLarkxPeerUserForChatOnlyMatchesDirectChats(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now()
	rows := []InboxRow{
		{ID: "larkx:dm-1", UpdatedAt: now, Data: []byte(`{
			"id":"larkx:dm-1","source":"larkx","kind":"dm",
			"connector":{"tags":[
				{"key":"chat","value":"dm-chat"},
				{"key":"sender","value":"peer-9"}
			]}}`)},
		{ID: "larkx:group-1", UpdatedAt: now, Data: []byte(`{
			"id":"larkx:group-1","source":"larkx","kind":"group",
			"connector":{"tags":[
				{"key":"chat","value":"group-chat"},
				{"key":"sender","value":"group-author"}
			]}}`)},
		{ID: "larkx:mention-1", UpdatedAt: now, Data: []byte(`{
			"id":"larkx:mention-1","source":"larkx","kind":"mention",
			"connector":{"tags":[
				{"key":"chat","value":"mention-chat"},
				{"key":"sender","value":"mention-author"}
			]}}`)},
	}
	if err := d.PutInboxItems(ctx, rows); err != nil {
		t.Fatal(err)
	}

	peer, found, err := d.LarkxPeerUserForChat(ctx, "dm-chat")
	if err != nil || !found || peer != "peer-9" {
		t.Fatalf("dm chat peer = %q found=%v err=%v, want peer-9", peer, found, err)
	}
	for _, chat := range []string{"group-chat", "mention-chat", "missing-chat", ""} {
		if _, found, err := d.LarkxPeerUserForChat(ctx, chat); err != nil || found {
			t.Fatalf("chat %q peer resolution = found=%v err=%v, want fail-open not found", chat, found, err)
		}
	}
}
