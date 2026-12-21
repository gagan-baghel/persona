package mail

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Moves uses the same per-account lock and sessions as reads. The host
// renders the summary and any per-message diagnostics in the caller's language.
type Moves struct {
	imap        *IMAP
	text        MoveText
	beforeChunk func(int, *imapclient.Client)
}

func (s *IMAP) Moves(text MoveText, beforeChunk func(int, *imapclient.Client)) *Moves {
	return &Moves{imap: s, text: text, beforeChunk: beforeChunk}
}

type MoveText func(key string, args map[string]any) string

type MoveError struct {
	code   string
	key    string
	status int
}

func (e MoveError) Error() string   { return e.code }
func (e MoveError) Key() string     { return "mail-errors." + e.key }
func (e MoveError) Code() string    { return e.code }
func (e MoveError) HTTPStatus() int { return e.status }

var (
	MoveApprovalRequired = MoveError{"approval_required", "move_approval_required", http.StatusForbidden}
	InvalidMove          = MoveError{"invalid_params", "move_invalid", http.StatusBadRequest}
	sameMoveMailbox      = MoveError{"invalid_params", "move_same_mailbox", http.StatusBadRequest}
	moveMailboxMissing   = MoveError{"mailbox_not_found", "move_mailbox_missing", http.StatusNotFound}
	moveMessageMissing   = MoveError{"message_not_found", "move_message_missing", http.StatusNotFound}
	moveValidityChanged  = MoveError{"mail_uid_validity_changed", "move_validity_changed", http.StatusConflict}
	moveGmailArchive     = MoveError{"unsupported", "move_gmail_archive", http.StatusUnprocessableEntity}
	moveUnsupported      = MoveError{"unsupported", "move_unsupported", http.StatusUnprocessableEntity}
	moveFailed           = MoveError{"mail_move_failed", "move_failed", http.StatusBadGateway}
	moveUnreachable      = MoveError{"mail_unreachable", "unreachable", http.StatusBadGateway}
	moveTimedOut         = MoveError{"mail_move_timeout", "move_timeout", http.StatusGatewayTimeout}
	movePartial          = MoveError{"mail_move_partial", "move_partial", http.StatusConflict}
	moveUnknown          = MoveError{"mail_move_unknown", "move_unknown", http.StatusConflict}
)

func isGmailAccount(a *MailAccount) bool {
	if a == nil {
		return false
	}
	if a.Provider == ProviderGmail {
		return true
	}
	host := strings.TrimSpace(a.IMAPHost)
	return strings.EqualFold(host, "imap.gmail.com") || strings.EqualFold(host, "imap.googlemail.com")
}

func (s *Moves) moveAccountReq(accountID string, req MoveRequest) (*MailAccount, error) {
	if accountID == "" || req.UIDValidity == 0 || req.Mailbox == "" ||
		(req.To == "") == (req.ToMailbox == "") || strings.ContainsRune(req.Mailbox+req.ToMailbox, 0) {
		return nil, InvalidMove
	}
	switch MailboxRole(req.To) {
	case "", RoleArchive, RoleJunk, RoleTrash, RoleInbox:
	default:
		return nil, InvalidMove
	}
	if sameMailbox(req.Mailbox, req.ToMailbox) {
		return nil, sameMoveMailbox
	}
	return s.imap.host.Account(accountID)
}

func (s *Moves) moveAccount(accountID string, uid uint32, req MoveRequest) (*MailAccount, error) {
	if uid == 0 {
		return nil, InvalidMove
	}
	return s.moveAccountReq(accountID, req)
}

// Only INBOX is case-insensitive in IMAP. Preserve the exact name for every other mailbox.
func sameMailbox(a, b string) bool {
	return a == b || strings.EqualFold(a, "INBOX") && strings.EqualFold(b, "INBOX")
}

func isSelectableMailbox(box *imap.ListData) bool {
	return !HasAttr(box.Attrs, imap.MailboxAttrNoSelect) && !HasAttr(box.Attrs, imap.MailboxAttrNonExistent)
}

func selectableMailbox(boxes []*imap.ListData, name string) (*imap.ListData, bool) {
	for _, box := range boxes {
		if !isSelectableMailbox(box) {
			continue
		}
		if sameMailbox(name, box.Mailbox) {
			return box, true
		}
	}
	return nil, false
}

// gmailAllMail resolves Gmail's All Mail mailbox strictly by the RFC 6154 \All SPECIAL-USE attribute so localized
// All Mail names work without ever falling back to a user-created "Archive" label.
func gmailAllMail(boxes []*imap.ListData) (string, bool) {
	for _, box := range boxes {
		if !isSelectableMailbox(box) {
			continue
		}
		if HasAttr(box.Attrs, imap.MailboxAttrAll) {
			return box.Mailbox, true
		}
	}
	return "", false
}

func moveDestination(boxes []*imap.ListData, req MoveRequest) (string, error) {
	var attr imap.MailboxAttr
	switch MailboxRole(req.To) {
	case RoleArchive:
		attr = imap.MailboxAttrArchive
	case RoleJunk:
		attr = imap.MailboxAttrJunk
	case RoleTrash:
		attr = imap.MailboxAttrTrash
	}
	var fallback string
	for _, box := range boxes {
		if !isSelectableMailbox(box) {
			continue
		}
		if req.ToMailbox != "" {
			if sameMailbox(req.ToMailbox, box.Mailbox) {
				return box.Mailbox, nil
			}
			continue
		}
		if attr != "" && HasAttr(box.Attrs, attr) {
			return box.Mailbox, nil
		}
		if fallback == "" && RoleOf(box.Mailbox, box.Attrs) == MailboxRole(req.To) {
			fallback = box.Mailbox
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", moveMailboxMissing
}

func resolveMoveDestination(boxes []*imap.ListData, source *imap.ListData, req MoveRequest, gmail bool) (string, error) {
	if gmail && MailboxRole(req.To) == RoleArchive {
		dest, ok := gmailAllMail(boxes)
		if HasAttr(source.Attrs, imap.MailboxAttrAll) || (ok && sameMailbox(source.Mailbox, dest)) {
			return "", sameMoveMailbox
		}
		if !sameMailbox(source.Mailbox, "INBOX") {
			return "", moveGmailArchive
		}
		if !ok {
			return "", moveMailboxMissing
		}
		return dest, nil
	}
	destination, err := moveDestination(boxes, req)
	if err != nil {
		return "", err
	}
	if sameMailbox(source.Mailbox, destination) {
		return "", sameMoveMailbox
	}
	return destination, nil
}

func moveCapabilities(c *imapclient.Client) (imap.CapSet, error) {
	caps := c.Caps()
	if Ended(c) {
		return nil, net.ErrClosed
	}
	if !caps.Has(imap.CapMove) && !caps.Has(imap.CapUIDPlus) {
		return nil, moveUnsupported
	}
	return caps, nil
}

// checkMove runs on the same selected connection as the write. For an approval preview it examines the mailbox
// read-only and only fetches the envelope needed to show the owner which message will move.
func checkMove(c *imapclient.Client, caps imap.CapSet, gmail bool, uid uint32, req MoveRequest, preview bool) (destination, subject string, err error) {
	boxes, err := c.List("", "*", ListOptionsFor(caps, nil)).Collect()
	if err != nil {
		return "", "", FailedAt("list move destinations", err)
	}
	// Require a name from LIST so an alternate spelling accepted by SELECT cannot bypass the same-mailbox check.
	source, ok := selectableMailbox(boxes, req.Mailbox)
	if !ok {
		return "", "", moveMailboxMissing
	}
	destination, err = resolveMoveDestination(boxes, source, req, gmail)
	if err != nil {
		return "", "", err
	}
	selected, err := c.Select(source.Mailbox, &imap.SelectOptions{ReadOnly: preview}).Wait()
	if err != nil {
		return "", "", FailedAt("select move source", err)
	}
	if selected.UIDValidity != req.UIDValidity {
		return "", "", moveValidityChanged
	}
	messages, err := c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true, Envelope: preview}).Collect()
	if err != nil {
		return "", "", FailedAt("find move source", err)
	}
	for _, message := range messages {
		if message.UID == imap.UID(uid) {
			if message.Envelope != nil {
				subject = message.Envelope.Subject
			}
			return destination, subject, nil
		}
	}
	return "", "", moveMessageMissing
}

func (s *Moves) MoveMessage(ctx context.Context, accountID string, uid uint32, req MoveRequest) (MoveResult, error) {
	a, err := s.moveAccount(accountID, uid, req)
	if err != nil {
		return MoveResult{}, err
	}
	var (
		result MoveResult
		phase  atomic.Uint32
	)
	err = s.imap.WithConnTimeoutRetry(ctx, a, "move message", NetworkTimeout, func(c *imapclient.Client, deadline time.Time) error {
		caps, err := moveCapabilities(c)
		if err != nil {
			return err
		}
		dest, _, err := checkMove(c, caps, isGmailAccount(a), uid, req, false)
		if err != nil {
			return err
		}
		// Check capabilities again after selecting the source. A server that closed while preparing the move
		// has not seen a write and can still be reconnected using the normal rules.
		caps, err = moveCapabilities(c)
		if err != nil {
			return err
		}
		beforeWrite := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !time.Now().Before(deadline) || phase.Load() == moveStopped {
				return ErrTimedOut
			}
			return nil
		}
		var copied atomic.Pointer[imap.CopyData]
		mapping, err := moveChunkOnConn(c, caps, []uint32{uid}, dest, &phase, &copied, beforeWrite)
		result = MoveResult{Mailbox: dest, UID: mapping.uids[uid], UIDValidity: mapping.validity}
		return err
	}, func() bool { return phase.Load() == movePreparing })
	if err == nil {
		return result, nil
	}
	// Seal the operation even if the callback is still finishing after the caller cancelled or timed out.
	prev := phase.Swap(moveStopped)
	if prev == movePreparing {
		return MoveResult{}, err
	}
	_, failure := classifyMoveFailure(prev, err)
	return MoveResult{}, failure
}

// BAD rejects a native command. NO can follow an applied MOVE (RFC 6851
// section 3.3), but rejects COPY. After COPY a destination copy is known.
func classifyMoveFailure(phase uint32, err error) (BatchMoveStatus, MoveError) {
	if phase == moveCopied {
		return BatchMovePartial, movePartial
	}
	var response *imap.Error
	if errors.As(err, &response) && (response.Type == imap.StatusResponseTypeBad ||
		phase == moveCopying && response.Type == imap.StatusResponseTypeNo) {
		return BatchMoveFailed, moveFailed
	}
	return BatchMoveUnknown, moveUnknown
}

const (
	movePreparing uint32 = iota
	moveNative
	moveCopying
	moveCopied
	moveStopped
)

// MoveResponseError keeps expected failures and hides raw provider replies from API and tool callers.
func MoveResponseError(err error) MoveError {
	var coded MoveError
	var unreachable *UnreachableError
	switch {
	case errors.As(err, &unreachable):
		return moveUnreachable
	case errors.As(err, &coded):
		return coded
	case errors.Is(err, ErrTimedOut), errors.Is(err, context.DeadlineExceeded):
		return moveTimedOut
	default:
		return moveFailed
	}
}
