package mail

import (
	"reflect"
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestIntakeMailboxRoles(t *testing.T) {
	for _, attr := range []imap.MailboxAttr{imap.MailboxAttrNoSelect, imap.MailboxAttrNonExistent, imap.MailboxAttrAll,
		imap.MailboxAttrFlagged, imap.MailboxAttrImportant, imap.MailboxAttrSent, imap.MailboxAttrDrafts, imap.MailboxAttrTrash, imap.MailboxAttrJunk} {
		if intakeMailbox(&imap.ListData{Mailbox: "localized name", Attrs: []imap.MailboxAttr{attr}}) {
			t.Errorf("included mailbox with role %q", attr)
		}
	}
	for _, name := range []string{"Drafts", "Sent Items", "Trash", "Spam", "已发送", "草稿箱", "垃圾箱", "[Gmail]/All Mail", "[Google Mail]/Starred"} {
		if intakeMailbox(&imap.ListData{Mailbox: name}) {
			t.Errorf("included system mailbox %q", name)
		}
	}
	for _, name := range []string{"Reports/Sent", "Starred", "Important", "Apple", "大小写"} {
		if !intakeMailbox(&imap.ListData{Mailbox: name}) {
			t.Errorf("excluded custom mailbox %q", name)
		}
	}
	if !intakeMailbox(&imap.ListData{Mailbox: "归档", Attrs: []imap.MailboxAttr{imap.MailboxAttrArchive}}) {
		t.Error("excluded selectable archive")
	}
}

func TestIntakeGroupsOneGenerationAndFiltersReplays(t *testing.T) {
	page := []MailSummary{
		{UID: 9, Subject: "Re: Plan", MessageID: "copy"},
		{UID: 8, From: Address{Email: "a@example.com"}},
		{UID: 7, Subject: "[team] PLAN", MessageID: "copy"},
		{UID: 6, From: Address{Email: "b@example.com"}},
		{UID: 5, Subject: "Plan", MessageID: "prior"},
		{UID: 4, Subject: "No ID", Snippet: "previous page"},
	}
	previous := map[string]bool{"id:prior": true, IntakeReceipt(page[5]): true}
	page = append(page, page[0])
	var keys []string
	var groups [][]uint32
	for key, messages := range IntakeThreads(page, previous) {
		keys = append(keys, key)
		var uids []uint32
		for _, m := range messages {
			uids = append(uids, m.UID)
		}
		groups = append(groups, uids)
	}
	if !slices.Equal(keys, []string{ThreadKey("Plan", ""), ThreadKey("", "a@example.com"), ThreadKey("", "b@example.com")}) ||
		!reflect.DeepEqual(groups, [][]uint32{{7, 9}, {8}, {6}}) {
		t.Fatalf("thread order %v, targets %v", keys, groups)
	}
	// Another mailbox can reuse every UID and Message-ID on this page.
	n := 0
	for _, messages := range IntakeThreads(page, nil) {
		n += len(messages)
	}
	if n != 6 || page[0].UID != 9 || page[4].UID != 5 {
		t.Fatalf("first pass changed source or suppressed another folder, got %d", n)
	}
}
