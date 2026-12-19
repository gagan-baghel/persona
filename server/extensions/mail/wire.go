// Package mail provides Mail contracts, provider presets and message parsing
// for standalone and built-in consumers.
//
//persona:layer library
package mail

import (
	"encoding/hex"

	"github.com/nwverse/persona/sdk/go/mailwire"
)

// The host also reads these values in builds without the Mail extension.
type (
	Address           = mailwire.Address
	MailAccountID     = mailwire.MailAccountID
	MailMessageID     = mailwire.MailMessageID
	MailAttachmentID  = mailwire.MailAttachmentID
	OAuthClientID     = mailwire.OAuthClientID
	MailAccountStatus = mailwire.MailAccountStatus
	MailboxRole       = mailwire.MailboxRole
	MailAccount       = mailwire.MailAccount
	OAuthCreds        = mailwire.OAuthCreds
	AddAccountRequest = mailwire.AddAccountRequest
	Mailbox           = mailwire.Mailbox
	MailSummary       = mailwire.MailSummary
	Attachment        = mailwire.Attachment
	MailMessage       = mailwire.MailMessage
	ListOptions       = mailwire.ListOptions
	ListResult        = mailwire.ListResult
	SetFlagsRequest   = mailwire.SetFlagsRequest
	MoveRequest       = mailwire.MoveRequest
	MoveResult        = mailwire.MoveResult
	BatchMoveStatus   = mailwire.BatchMoveStatus
	BatchMoveRequest  = mailwire.BatchMoveRequest
	BatchMoveItem     = mailwire.BatchMoveItem
	BatchMoveResult   = mailwire.BatchMoveResult
	SendRequest       = mailwire.SendRequest
	MessageIDs        = mailwire.MessageIDs
)

const (
	AuthPassword = mailwire.AuthPassword

	ProviderGmail  = mailwire.ProviderGmail
	ProviderIMAP   = mailwire.ProviderIMAP
	ProviderFeishu = mailwire.ProviderFeishu

	MailAccountStatusOK    = mailwire.MailAccountStatusOK
	MailAccountStatusError = mailwire.MailAccountStatusError

	RoleInbox   = mailwire.RoleInbox
	RoleSent    = mailwire.RoleSent
	RoleDrafts  = mailwire.RoleDrafts
	RoleTrash   = mailwire.RoleTrash
	RoleArchive = mailwire.RoleArchive
	RoleJunk    = mailwire.RoleJunk

	BatchMoveMoved   = mailwire.BatchMoveMoved
	BatchMoveMissing = mailwire.BatchMoveMissing
	BatchMoveFailed  = mailwire.BatchMoveFailed
	BatchMovePartial = mailwire.BatchMovePartial
	BatchMoveUnknown = mailwire.BatchMoveUnknown
	BatchMoveSkipped = mailwire.BatchMoveSkipped
)

// FormatAccountID encodes the six random bytes chosen when adding an account.
func FormatAccountID(b [6]byte) MailAccountID {
	return MailAccountID("acc_" + hex.EncodeToString(b[:]))
}

// FolderKey identifies the account and mailbox across Inbox and archive cursors.
func FolderKey(account MailAccountID, mailbox string) string {
	return mailwire.FolderKey(account.String(), mailbox)
}
