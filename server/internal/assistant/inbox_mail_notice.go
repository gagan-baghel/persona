package assistant

import (
	"maps"

	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// mailNoticeFailures gives automatic recovery two complete mail rounds before a
// transient read failure appears in the apps. A refused login needs action now.
const mailNoticeFailures = 3

// recordMailReads updates visible notices under b.mu. Polls without mail preserve
// state; a complete mail round replaces it, clearing recovered or removed accounts.
// Older source managers omit Notice, so those rounds still use the legacy local grace counter.
func (b *inboxBook) recordMailReads(r assistantwire.InboxRound) bool {
	if _, there := r.Names["mail"]; r.MailReadError != "" || r.Mail == nil && (r.Names == nil || there) {
		return false
	}
	notices, failures := inboxview.MailReadNotices(r.Mail, b.mailReadErrs, b.mailReadFailures, mailNoticeFailures)
	changed := !maps.Equal(notices, b.mailReadErrs)
	b.mailReadErrs, b.mailReadFailures = notices, failures
	return changed
}
