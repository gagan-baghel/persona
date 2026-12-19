package mailwire

import (
	"net/http"

	"github.com/nwverse/persona/sdk/go/wire"
)

// RuntimeConfig travels over the authenticated process pipe only. The key
// is scoped to Mail. It cannot open the database or other connectors' data.
type RuntimeConfig struct {
	Key                               []byte
	GoogleClientID, MicrosoftClientID OAuthClientID
	GoogleProxy, MicrosoftRedirect    string
}
type AccountSnapshot struct {
	Config RuntimeConfig
	Rows   []AccountRow
}
type ClientSetting struct {
	Enc   string `json:"enc"`
	Found bool   `json:"found,omitempty"`
}

// HTTPRequest carries the old Mail route after the manager has authenticated
// it. Only content negotiation and range headers cross the process boundary.
type HTTPRequest struct {
	Method, URI, Language string
	Header                http.Header
	Body                  []byte
}
type HTTPResponse struct {
	Code   int
	Header http.Header
	Body   []byte
}

type MessageRef struct {
	Account    MailAccountID
	Mailbox    string
	UID        uint32
	UIDs       []uint32
	Attachment MailAttachmentID
	Max        int64
}
type File struct {
	Metadata Attachment
	Data     []byte
}
type Body struct {
	Message  *MailMessage
	Degraded bool
}
type Call struct {
	wire.ConnectorCallParams
	Language string
}
type Approval struct {
	Action  wire.ConnectorAction `json:"action"`
	Summary string               `json:"summary"`
	Files   string               `json:"files,omitempty"`
	Token   string               `json:"token,omitempty"`
}
type Apply struct {
	wire.ConnectorDoParams
	Token         string
	FilesApproved bool
	Language      string
}
type Result struct {
	wire.ConnectorCallResult
	Failed bool `json:"failed,omitempty"`
}
type JSONResult struct {
	Data      []byte
	Available bool
}
type SyncNote struct {
	Stage   string
	Account MailAccountID
	Code    string
}
type Changes struct {
	wire.ConnectorChangesResult
	Accounts []MailAccountID
	Notes    []SyncNote
	Failure  string
}
