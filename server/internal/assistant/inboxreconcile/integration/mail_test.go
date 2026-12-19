package integration_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestMailReplayAfterReload(t *testing.T) {
	const legacy = "legacy@example.test"
	thread := []assistantwire.InboxMailSummary{
		{UID: 1, MessageID: "first@example.test"},
		{UID: 2, Subject: "No Message-ID", Snippet: "same content"},
	}
	_, receipts := inboxreconcile.RememberMail(nil, legacy, thread)
	// The next page retains only the latest message of this thread.
	uids, receipts := inboxreconcile.RememberMail(receipts, "", thread[1:])
	if len(uids) != 1 || uids[0] != 2 || inboxreconcile.NewestUID(thread) != 2 || inboxreconcile.NewestUID(nil) != 0 {
		t.Fatalf("wrong current targets %v", uids)
	}
	item := assistant.InboxItem{MailReceipts: receipts}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var restored assistant.InboxItem
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	index := make(map[string]bool)
	inboxreconcile.IndexMail(index, restored.MailReceipts, "")
	thread[0].UID, thread[1].UID = 7, 8
	page := append(thread, assistantwire.InboxMailSummary{UID: 9, MessageID: legacy},
		assistantwire.InboxMailSummary{UID: 1, MessageID: "new@example.test"})
	got := inboxreconcile.WithoutMailReplays(page, index)
	if len(got) != 1 || got[0].UID != 1 || page[0].UID != 7 || len(index) != 3 {
		t.Fatalf("filtered page %+v, source %+v, receipts %v", got, page, index)
	}
}
