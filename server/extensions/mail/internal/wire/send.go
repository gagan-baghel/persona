package wire

import "github.com/nwverse/persona/sdk/go/mailwire"

// A Draft extends the original send arguments only for the tool. Files are
// references to existing, content-addressed parts, never paths or inline data.
type Draft struct {
	mailwire.SendRequest
	Attachments []AttachmentRef `json:"attachments,omitempty"`
}

type AttachmentRef struct {
	AccountID mailwire.MailAccountID    `json:"account_id"`
	Mailbox   string                    `json:"mailbox"`
	UID       uint32                    `json:"uid"`
	ID        mailwire.MailAttachmentID `json:"attachment_id"`
	Filename  string                    `json:"filename"`
}
