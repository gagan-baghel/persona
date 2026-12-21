package inboxread

import (
	"strings"
	"time"
)

// SoftMessage is one received batch message the soft Inbox-to-task matcher compares. It is a read-only view of the
// root's InboxChainMessage: the root converts the chain under the book lock, and this package never sees the mutable
// item graph. Fields stay unexported so a new library record adds no exported-field count; NewSoftMessage is the only
// constructor.
type SoftMessage struct {
	sender string
	text   string
	at     *time.Time
}

// NewSoftMessage builds a SoftMessage from one received chain message.
func NewSoftMessage(sender, text string, at *time.Time) SoftMessage {
	return SoftMessage{sender: sender, text: text, at: at}
}

// Sender is the message author.
func (m SoftMessage) Sender() string { return m.sender }

// Text is the message body.
func (m SoftMessage) Text() string { return m.text }

// At is the message time, nil when the source row has none.
func (m SoftMessage) At() *time.Time { return m.at }

// SoftItem is the read-only slice of an Inbox item the soft matcher needs to judge topic identity and strength. The
// root builds it from a locked snapshot; the matcher computes only from these arguments.
type SoftItem struct {
	source      string
	account     string
	last        string
	sender      string
	where       string
	title       string
	titleBy     string
	preview     string
	larkPresent bool
	larkFeedID  string
	messages    []SoftMessage
}

// NewSoftItem builds a SoftItem. larkPresent reports whether the item carries a Lark struct; larkFeedID is its feed
// id (empty for non-Lark rows).
func NewSoftItem(
	source, account, last, sender, where, title, titleBy, preview string,
	larkPresent bool, larkFeedID string, messages []SoftMessage,
) SoftItem {
	return SoftItem{
		source:      source,
		account:     account,
		last:        last,
		sender:      sender,
		where:       where,
		title:       title,
		titleBy:     titleBy,
		preview:     preview,
		larkPresent: larkPresent,
		larkFeedID:  larkFeedID,
		messages:    messages,
	}
}

// Messages returns the received batch messages in chain order.
func (it SoftItem) Messages() []SoftMessage { return it.messages }

// SoftPlace names the group identity the matcher may use for an item: its explicit Where, otherwise its title.
// A rewritten topic title cannot attest the source group name in legacy rows, so an item whose title was rewritten
// (TitleBy set) and has no Where offers no group identity.
func SoftPlace(it SoftItem) string {
	if it.where != "" {
		return it.where
	}
	if it.titleBy != "" {
		return ""
	}
	return it.title
}

// SoftStrong reports whether task text has a strong, source-local match to the item: the sender phrase, a
// discriminating shared URL or a long distinct body contained in the task text, or the same evidence on the preview.
// Preview is source text, unlike the generated summary and surrounding Context.
func SoftStrong(text string, it SoftItem) bool {
	if SoftPhrase(text, it.sender) {
		return true
	}
	for _, m := range it.messages {
		if SoftSharedURL(text, m.text) || SoftDistinct(m.text) && strings.Contains(SoftNormalize(text), SoftNormalize(m.text)) {
			return true
		}
	}
	return SoftSharedURL(text, it.preview) || SoftDistinct(it.preview) && strings.Contains(SoftNormalize(text), SoftNormalize(it.preview))
}

// SoftEquivalent reports whether two items are the same source topic. Equivalence needs a message, not overlapping
// context: source-local positions never identify a cross-source message. The complete matching topic must be
// pairwise equivalent; transitive context overlap is not proof.
func SoftEquivalent(a, b SoftItem) bool {
	if SoftNormalize(SoftPlace(a)) != SoftNormalize(SoftPlace(b)) {
		return false
	}
	if a.source == b.source && a.account == b.account && a.last != "" && a.last == b.last &&
		a.larkPresent && b.larkPresent && a.larkFeedID != "" && a.larkFeedID == b.larkFeedID {
		return true
	}
	if a.source == b.source {
		if !a.larkPresent || !b.larkPresent || a.larkFeedID == "" || a.larkFeedID != b.larkFeedID || a.account != b.account {
			return false
		}
	}
	for _, x := range a.messages {
		for _, y := range b.messages {
			if x.at == nil || y.at == nil || x.sender == "" || SoftNormalize(x.sender) != SoftNormalize(y.sender) {
				continue
			}
			d := x.at.Sub(*y.at)
			if d < -2*time.Minute || d > 2*time.Minute {
				continue
			}
			if SoftDistinct(x.text) && SoftNormalize(x.text) == SoftNormalize(y.text) || SoftSharedURL(x.text, y.text) {
				return true
			}
		}
	}
	return false
}
