package mailwire

import (
	"context"
	"encoding/json"
	"errors"
)

// Tool names exposed to Claude through MCP. The hub intercepts anything with a
// "mail_" prefix and routes it to Call.
const (
	ToolAccounts = "mail_accounts"
	ToolSearch   = "mail_search"
	ToolRead     = "mail_read"
	ToolSend     = "mail_send"
	ToolMove     = "mail_move"
	// ToolSaveAttachment writes a file on the machine the agent runs on, so that machine's node answers it
	// (node/mailattachment.go) with the bytes FetchAttachment hands over its mail.attachment request; it is listed
	// here with the others so that it comes and goes with mail.
	ToolSaveAttachment = "mail_save_attachment"
)

// MaxSavedAttachment bounds an attachment FetchAttachment hands over for mail_save_attachment: it crosses the node's
// connection in one message (base64 in JSON, about 4/3 of it, under the connection's 64 MiB line), and 25 MB is the
// most most providers let a mail carry.
const MaxSavedAttachment = 25 << 20

// MaxBatchMove bounds how many UIDs one batch move request may accept before deduplication.
const MaxBatchMove = 500

// ErrAccountExists: the address already has an account (HTTP 409). Changing its servers or password means deleting
// it and adding it again, and the message says so.
var ErrAccountExists = errors.New("已经添加过了")

// ErrNoAccount: there is no account with that ID.
var ErrNoAccount = errors.New("no such mail account")

// ErrMaybeSent is in the error of a send that failed after the SMTP server got the whole message but before it answered
// it: the server may have taken it, so a caller that sends at most once treats the send as in doubt, not as not sent
// (#9166).
var ErrMaybeSent = errors.New("the server got the message but did not answer it, so it may have gone")

// ErrLoginRefused marks a confirmed credential rejection on a mail read.
var ErrLoginRefused = errors.New("mail login refused")

// ErrTimedOut is an operation on an account that ran past networkTimeout (the inbox counts it as a timeout, not a
// failure).
var ErrTimedOut = errors.New("imap: operation timed out")

// Preserve errors.Is identities across stdio without depending on the
// provider's diagnostic text or the language of the current request.
var serviceErrors = []struct {
	code string
	err  error
}{
	{"maybe_sent", ErrMaybeSent},
	{"mail_timeout", ErrTimedOut},
	{"mail_login_refused", ErrLoginRefused},
	{"mail_account_missing", ErrNoAccount},
	{"mail_account_exists", ErrAccountExists},
}

func ErrorCode(err error) string {
	for _, known := range serviceErrors {
		if errors.Is(err, known.err) {
			return known.code
		}
	}
	return ""
}

func ServiceError(code string) error {
	for _, known := range serviceErrors {
		if known.code == code {
			return known.err
		}
	}
	return nil
}

// MicrosoftClientSetting is the settings row holding the Outlook client ID the user entered, sealed in its
// MicrosoftClientSealedField; the key rotation re-seals it (db.SealedSettings names it through these).
const (
	MicrosoftClientSetting     = "mail.microsoft_client"
	MicrosoftClientSealedField = "enc"
)

// AccountRow is one account as the mail module persists it: non-secret JSON plus ciphertext (mail_accounts).
type AccountRow struct {
	ID          string
	Email       string
	Data        json.RawMessage
	PasswordEnc string
	OAuthEnc    string
}

// Records is where accounts are persisted: Postgres (internal/db) in production, memory in tests.
// The host rewraps the program's sealed credentials with the manager key before writing Postgres.
type Records interface {
	MailAccounts(ctx context.Context) ([]AccountRow, error)
	ReplaceMailAccounts(ctx context.Context, rows []AccountRow) error
}

// MoveOutcome is the result of a prepared mail_move call: Single for uid or Batch for uids.
type MoveOutcome struct {
	Single *MoveResult
	Batch  *BatchMoveResult
}

// MarshalJSON encodes whichever move result is populated, preserving the single-message and batch wire shapes.
func (o MoveOutcome) MarshalJSON() ([]byte, error) {
	switch {
	case o.Single != nil && o.Batch == nil:
		return json.Marshal(o.Single)
	case o.Batch != nil && o.Single == nil:
		return json.Marshal(o.Batch)
	default:
		return nil, errors.New("mailwire: move outcome must hold exactly one result")
	}
}

// PreparedMove executes the single or batch move described by its approval summary.
type PreparedMove func(context.Context) (MoveOutcome, error)

// Archive is scoped to a single poll. Only the caller publishes its checkpoint.
type Archive interface {
	ReadFolder(ctx context.Context, account MailAccountID, mailbox string) (ArchivePage, error)
	GetMessage(ctx context.Context, accountID string, uid uint32, mailbox string) (*MailMessage, error)
	Cursor(complete bool) string
}
