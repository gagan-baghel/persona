package inboxreconcile

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// NewestUID is the folder's read-on-arrival baseline, zero for an empty page.
func NewestUID(msgs []assistantwire.InboxMailSummary) uint32 {
	var newest uint32
	for _, m := range msgs {
		newest = max(newest, m.UID)
	}
	return newest
}

func mailReceipt(m assistantwire.InboxMailSummary) string {
	return mailwire.Receipt(m.MessageID, m.From.Email, m.Date, m.Subject, m.Snippet)
}

// IndexMail includes the last Message-ID of items stored before receipts.
func IndexMail(index map[string]bool, receipts []string, legacy string) {
	if legacy != "" {
		index["id:"+legacy] = true
	}
	for _, key := range receipts {
		index[key] = true
	}
}

// RememberMail replaces the current UID targets while retaining stable
// identities from every page that has contributed to the thread.
func RememberMail(receipts []string, legacy string, msgs []assistantwire.InboxMailSummary) ([]uint32, []string) {
	uids := make([]uint32, len(msgs))
	keys := make(map[string]bool)
	IndexMail(keys, receipts, legacy)
	for i, m := range msgs {
		uids[i] = m.UID
		keys[mailReceipt(m)] = true
	}
	return uids, slices.Sorted(maps.Keys(keys))
}

// WithoutMailReplays keeps the source page intact for the other readers.
func WithoutMailReplays(msgs []assistantwire.InboxMailSummary, previous map[string]bool) []assistantwire.InboxMailSummary {
	return mailwire.WithoutReplays(msgs, previous, mailReceipt)
}
