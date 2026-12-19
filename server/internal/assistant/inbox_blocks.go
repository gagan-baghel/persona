package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The blocks of inbox items a connector moving out of the hub hands over in its things' extra (connector.MigratableConnectors,
// docs/protocol/connector-protocol.md "Connectors migrated out of hub"): the apps draw a document item's rows and a feed post's notices from
// them, and a document item's status changes go back to the connector (inbox.reply's changes, through the hub).

type InboxDoc = assistantwire.InboxDoc

type DocRow = assistantwire.DocRow

type DocField = assistantwire.DocField

type DocStatus = assistantwire.DocStatus

type DocOption = assistantwire.DocOption

type DocReply = assistantwire.DocReply

type DocChange = assistantwire.DocChange

// KindMoment is the kind of a company-feed item (someone commented on, replied to or @ed the user there).
const KindMoment = "moment"

type InboxMoment = assistantwire.InboxMoment

// KindDoc is the kind of a document item (someone @ed or commented on the user in a document).
const KindDoc = "doc"

// docOffers: the change moves a row the item lists to one of its status column's values.
func docOffers(d InboxDoc, ch DocChange) bool {
	for _, r := range d.Rows {
		for _, st := range r.Status {
			if r.Ref == ch.Ref && st.Field == ch.Field {
				for _, o := range st.Options {
					if o.Name == ch.Value {
						return true
					}
				}
			}
		}
	}
	return false
}

var errNoDocRow = i18n.ErrEnglish("inbox-errors.no_doc_row")

// setDocStatus moves one row's status of a document item (the user's tap): the item's connector does it
// (inbox.reply's changes, through the hub) and reads the document again.
func (s *Service) setDocStatus(ctx context.Context, id string, ch DocChange) (InboxItem, error) {
	b := &s.inbox
	b.mu.Lock()
	it, ok := b.items[id]
	var d InboxDoc
	if ok && it.Doc != nil {
		d = *it.Doc
	}
	b.mu.Unlock()
	if !ok || d.NoticeID == "" {
		return InboxItem{}, errNoInboxItem
	}
	if it.Connector != nil || migratedThread(it) == "" {
		return InboxItem{}, errCannotReply
	}
	if !docOffers(d, ch) {
		return InboxItem{}, errNoDocRow
	}
	return s.migratedDocStatus(ctx, it, ch)
}
