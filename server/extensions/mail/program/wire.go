package program

import (
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/mailwire"
	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

// Only the service and storage interfaces remain specific to the host.
type (
	Address           = portable.Address
	MailAccountID     = portable.MailAccountID
	MailMessageID     = portable.MailMessageID
	MailAttachmentID  = portable.MailAttachmentID
	OAuthClientID     = portable.OAuthClientID
	MailAccountStatus = portable.MailAccountStatus
	MailboxRole       = portable.MailboxRole
	MailAccount       = portable.MailAccount
	OAuthCreds        = portable.OAuthCreds
	AddAccountRequest = portable.AddAccountRequest
	Mailbox           = portable.Mailbox
	MailSummary       = portable.MailSummary
	Attachment        = portable.Attachment
	MailMessage       = portable.MailMessage
	ListOptions       = portable.ListOptions
	ListResult        = portable.ListResult
	SetFlagsRequest   = portable.SetFlagsRequest
	MoveRequest       = portable.MoveRequest
	MoveResult        = portable.MoveResult
	BatchMoveStatus   = portable.BatchMoveStatus
	BatchMoveRequest  = portable.BatchMoveRequest
	BatchMoveItem     = portable.BatchMoveItem
	BatchMoveResult   = portable.BatchMoveResult
	MoveOutcome       = mailwire.MoveOutcome
	SendRequest       = portable.SendRequest
	MessageIDs        = portable.MessageIDs
	AccountRow        = mailwire.AccountRow
	Records           = mailwire.Records
)

const (
	AuthPassword = portable.AuthPassword

	ProviderGmail  = portable.ProviderGmail
	ProviderIMAP   = portable.ProviderIMAP
	ProviderFeishu = portable.ProviderFeishu

	MailAccountStatusOK    = portable.MailAccountStatusOK
	MailAccountStatusError = portable.MailAccountStatusError

	RoleInbox   = portable.RoleInbox
	RoleSent    = portable.RoleSent
	RoleDrafts  = portable.RoleDrafts
	RoleTrash   = portable.RoleTrash
	RoleArchive = portable.RoleArchive
	RoleJunk    = portable.RoleJunk

	ToolAccounts       = mailwire.ToolAccounts
	ToolSearch         = mailwire.ToolSearch
	ToolRead           = mailwire.ToolRead
	ToolSend           = mailwire.ToolSend
	ToolMove           = mailwire.ToolMove
	ToolSaveAttachment = mailwire.ToolSaveAttachment

	MaxSavedAttachment = mailwire.MaxSavedAttachment
	MaxBatchMove       = mailwire.MaxBatchMove

	BatchMoveMoved   = portable.BatchMoveMoved
	BatchMoveMissing = portable.BatchMoveMissing
	BatchMoveFailed  = portable.BatchMoveFailed
	BatchMovePartial = portable.BatchMovePartial
	BatchMoveUnknown = portable.BatchMoveUnknown
	BatchMoveSkipped = portable.BatchMoveSkipped
)

var (
	ErrAccountExists = mailwire.ErrAccountExists
	ErrNoAccount     = mailwire.ErrNoAccount
	ErrMaybeSent     = mailwire.ErrMaybeSent
	ErrTimedOut      = mailwire.ErrTimedOut
)

// PasswordGuide is the package's PasswordGuide, for the core (mailwire.Service).
func (*Service) PasswordGuide(lang, email string) string {
	return PasswordGuide(i18n.Lang(lang), email)
}

// SendSummary is the package's SendSummary, for the core (mailwire.Service).
func (*Service) SendSummary(args json.RawMessage) (string, error) { return SendSummary(args) }

// ReadableText is the package's ReadableText, for the core (mailwire.Service).
func (*Service) ReadableText(html string) string { return ReadableText(html) }

// PlainText is the package's PlainText, for the core (mailwire.Service).
func (*Service) PlainText(html string) string { return PlainText(html) }
