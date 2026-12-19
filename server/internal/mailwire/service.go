package mailwire

import (
	"context"
	"encoding/json"
	"net/http"

	sdk "github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	MaxSavedAttachment         = sdk.MaxSavedAttachment
	MaxBatchMove               = sdk.MaxBatchMove
	ToolAccounts               = sdk.ToolAccounts
	ToolSearch                 = sdk.ToolSearch
	ToolRead                   = sdk.ToolRead
	ToolSend                   = sdk.ToolSend
	ToolMove                   = sdk.ToolMove
	ToolSaveAttachment         = sdk.ToolSaveAttachment
	MicrosoftClientSetting     = sdk.MicrosoftClientSetting
	MicrosoftClientSealedField = sdk.MicrosoftClientSealedField
)

var (
	ErrAccountExists = sdk.ErrAccountExists
	ErrNoAccount     = sdk.ErrNoAccount
	ErrMaybeSent     = sdk.ErrMaybeSent
	ErrLoginRefused  = sdk.ErrLoginRefused
	ErrTimedOut      = sdk.ErrTimedOut
)

type (
	AccountRow   = sdk.AccountRow
	Records      = sdk.Records
	MoveOutcome  = sdk.MoveOutcome
	PreparedMove = sdk.PreparedMove
	Archive      = sdk.Archive
)

// Store is the manager's Mail storage boundary: the accounts' rows and the settings it keeps (the Outlook client
// ID).
type Store interface {
	Records
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// Service forwards existing manager calls to the active Mail program.
type Service interface {
	Handler() http.Handler
	CallApprovedSend(ctx context.Context, args json.RawMessage, files func(context.Context, string, json.RawMessage) bool) (proto.ToolResult, string)
	// CallJSON is a read tool's answer as JSON for subscriptions (connector.ReadJSON); ok is false for a tool without one.
	CallJSON(ctx context.Context, name string, args json.RawMessage) (out json.RawMessage, ok bool, err error)
	ListAccounts() ([]MailAccount, error)
	IntakeMailboxes(ctx context.Context, accountID string) ([]string, error)
	ListMessages(ctx context.Context, opts ListOptions) (*ListResult, error)
	GetMessage(ctx context.Context, accountID string, uid uint32, mailbox string) (*MailMessage, error)
	// SeenFlags is, for each of uids still in mailbox, whether it is seen; one it no longer has is not in the map.
	SeenFlags(ctx context.Context, accountID, mailbox string, uids []uint32) (map[uint32]bool, error)
	Send(ctx context.Context, req SendRequest) error
	// FetchAttachment is one attachment's bytes for mail_save_attachment (the node's mail.attachment), at most max.
	FetchAttachment(ctx context.Context, accountID string, uid uint32, mailbox, id string, max int64) (Attachment, []byte, error)
	AddAccount(req AddAccountRequest) (*MailAccount, error)
	DeleteAccount(id string) error
	// ExportAccount and ImportAccount move an account to another manager (extmgr's sources.go); the JSON holds its
	// secrets.
	ExportAccount(id string) ([]byte, error)
	ImportAccount(data []byte) (*MailAccount, error)

	// PasswordGuide is, in lang, where the provider of email makes the authorization code its mail clients sign in
	// with; "" when the domain has no such steps.
	PasswordGuide(lang, email string) string
	// SendSummary is mail_send's arguments as the approval card says them, or why they are not mail_send's.
	SendSummary(args json.RawMessage) (string, error)
	// PrepareMove reads the target message(s) and resolves the destination for the approval card. Run the returned
	// move only after the owner approves that card.
	PrepareMove(ctx context.Context, args json.RawMessage) (summary string, move PreparedMove, err error)
	// ReadableText is a message's HTML body as readable text (paragraphs kept); PlainText the same on one line.
	ReadableText(html string) string
	PlainText(html string) string
}
