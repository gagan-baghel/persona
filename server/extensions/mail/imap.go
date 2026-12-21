package mail

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const (
	defaultListLimit = 50
	maxListLimit     = 200
	SnippetRunes     = 160
	// SnippetBytes is how much of the message body a list fetch asks for.
	// It is a BODY.PEEK partial section, so the rest never leaves the server.
	SnippetBytes = 2048
)

// AccountLock serializes IMAP use of one account: connections are stateful
// (SELECT), so commands must not interleave. Unlike a sync.Mutex it is taken
// with a ctx: a caller whose ctx ends while it waits leaves the queue with
// ctx.Err() instead of taking its turn only to find out. Before (#2344) such
// a caller held everyone up for nothing, and on its turn dropped the cached
// connection on the way out, so the next live caller had to reconnect.
type AccountLock chan struct{}

// Acquire takes the lock, or returns ctx's error once ctx ends first. A ctx
// that is already over never takes the lock, even a free one.
func (l AccountLock) Acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TryAcquire takes the lock without blocking, reporting whether it succeeded.
func (l AccountLock) TryAcquire() bool {
	select {
	case l <- struct{}{}:
		return true
	default:
		return false
	}
}

// Release gives the lock back; the caller must hold it.
func (l AccountLock) Release() { <-l }

// Mailboxes lists the mailboxes of an account with their role and counters.
func (s *IMAP) Mailboxes(ctx context.Context, id string) ([]Mailbox, error) {
	a, err := s.host.Account(id)
	if err != nil {
		return nil, err
	}
	statusOpts := &imap.StatusOptions{NumMessages: true, NumUnseen: true}
	var out []Mailbox
	err = s.withConn(ctx, a, "mailboxes", func(c *imapclient.Client) error {
		out = nil
		data, err := c.List("", "*", ListOptionsFor(c.Caps(), statusOpts)).Collect()
		if err != nil {
			return err
		}
		needStatus := make([]*imap.ListData, 0, len(data))
		for _, ld := range data {
			if HasAttr(ld.Attrs, imap.MailboxAttrNoSelect) || HasAttr(ld.Attrs, imap.MailboxAttrNonExistent) {
				continue
			}
			mb := Mailbox{Name: ld.Mailbox, Role: RoleOf(ld.Mailbox, ld.Attrs)}
			if ld.Status != nil {
				if ld.Status.NumMessages != nil {
					mb.Total = int(*ld.Status.NumMessages)
				}
				if ld.Status.NumUnseen != nil {
					mb.Unseen = int(*ld.Status.NumUnseen)
				}
				out = append(out, mb)
			} else {
				needStatus = append(needStatus, ld)
				out = append(out, mb)
			}
		}
		// Servers without LIST-STATUS: fall back to one STATUS per mailbox.
		for _, ld := range needStatus {
			st, err := c.Status(ld.Mailbox, statusOpts).Wait()
			if err != nil {
				continue
			}
			for j := range out {
				if out[j].Name == ld.Mailbox {
					if st.NumMessages != nil {
						out[j].Total = int(*st.NumMessages)
					}
					if st.NumUnseen != nil {
						out[j].Unseen = int(*st.NumUnseen)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListOptionsFor asks LIST only for the return options the server can take. RETURN
// needs LIST-EXTENDED (implied by IMAP4rev2): QQ Mail advertises none of these
// and never answers a LIST that carries RETURN, so such servers get a plain LIST
// and roles come from mailbox names, counters from one STATUS per mailbox.
// SPECIAL-USE is still asked of IMAP4rev2 servers, as it always was. status may
// be nil.
func ListOptionsFor(caps imap.CapSet, status *imap.StatusOptions) *imap.ListOptions {
	opts := &imap.ListOptions{}
	if !caps.Has(imap.CapListExtended) {
		return opts
	}
	opts.ReturnSpecialUse = caps.Has(imap.CapSpecialUse) || caps.Has(imap.CapIMAP4rev2)
	if status != nil && caps.Has(imap.CapListStatus) {
		opts.ReturnStatus = status
	}
	return opts
}

// RoleOf maps a mailbox name and its SPECIAL-USE attributes to a role.
func RoleOf(name string, attrs []imap.MailboxAttr) MailboxRole {
	if strings.EqualFold(name, "INBOX") {
		return RoleInbox
	}
	for _, attr := range attrs {
		switch attr {
		case imap.MailboxAttrSent:
			return RoleSent
		case imap.MailboxAttrDrafts:
			return RoleDrafts
		case imap.MailboxAttrTrash:
			return RoleTrash
		case imap.MailboxAttrArchive:
			return RoleArchive
		case imap.MailboxAttrJunk:
			return RoleJunk
		case imap.MailboxAttrAll:
			// Gmail's "All Mail": not one of the roles the protocol defines.
			continue
		}
	}
	// Providers that do not set SPECIAL-USE: guess from the name.
	switch strings.ToLower(name) {
	case "sent", "sent items", "sent messages", "sent mail":
		return RoleSent
	case "drafts", "draft":
		return RoleDrafts
	case "trash", "deleted items", "deleted messages", "bin":
		return RoleTrash
	case "archive", "archives":
		return RoleArchive
	case "junk", "spam", "junk e-mail", "bulk mail":
		return RoleJunk
	}
	return ""
}

func HasAttr(attrs []imap.MailboxAttr, want imap.MailboxAttr) bool {
	for _, a := range attrs {
		if a == want {
			return true
		}
	}
	return false
}
