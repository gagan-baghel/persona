// Package mailwire connects the server to the Mail service. Alias the public
// API values so callers keep the same types even in builds without Mail.
package mailwire

import contract "github.com/nwverse/persona/sdk/go/mailwire"

type (
	ArchivePage       = contract.ArchivePage
	Address           = contract.Address
	MailAccountID     = contract.MailAccountID
	MailMessageID     = contract.MailMessageID
	MailAttachmentID  = contract.MailAttachmentID
	OAuthClientID     = contract.OAuthClientID
	MailAccountStatus = contract.MailAccountStatus
	MailboxRole       = contract.MailboxRole
	MailAccount       = contract.MailAccount
	OAuthCreds        = contract.OAuthCreds
	AddAccountRequest = contract.AddAccountRequest
	Mailbox           = contract.Mailbox
	MailSummary       = contract.MailSummary
	Attachment        = contract.Attachment
	MailMessage       = contract.MailMessage
	ListOptions       = contract.ListOptions
	ListResult        = contract.ListResult
	SetFlagsRequest   = contract.SetFlagsRequest
	MoveRequest       = contract.MoveRequest
	MoveResult        = contract.MoveResult
	BatchMoveStatus   = contract.BatchMoveStatus
	BatchMoveRequest  = contract.BatchMoveRequest
	BatchMoveItem     = contract.BatchMoveItem
	BatchMoveResult   = contract.BatchMoveResult
	SendRequest       = contract.SendRequest
	MessageIDs        = contract.MessageIDs
)

const (
	AuthPassword = contract.AuthPassword

	ProviderGmail  = contract.ProviderGmail
	ProviderIMAP   = contract.ProviderIMAP
	ProviderFeishu = contract.ProviderFeishu

	MailAccountStatusOK    = contract.MailAccountStatusOK
	MailAccountStatusError = contract.MailAccountStatusError

	RoleInbox   = contract.RoleInbox
	RoleSent    = contract.RoleSent
	RoleDrafts  = contract.RoleDrafts
	RoleTrash   = contract.RoleTrash
	RoleArchive = contract.RoleArchive
	RoleJunk    = contract.RoleJunk

	BatchMoveMoved   = contract.BatchMoveMoved
	BatchMoveMissing = contract.BatchMoveMissing
	BatchMoveFailed  = contract.BatchMoveFailed
	BatchMovePartial = contract.BatchMovePartial
	BatchMoveUnknown = contract.BatchMoveUnknown
	BatchMoveSkipped = contract.BatchMoveSkipped
)
